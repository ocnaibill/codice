package updater

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ocnaibill/codice/backend/internal/updates"
)

const (
	versionVar  = "CODICE_VERSION"
	journalFile = "journal.json"
	composeOld  = "compose-before.yml"
	composeNew  = "compose-after.yml"
	copySuffix  = "_antes_da_atualizacao"
	maxAttempts = 3
)

// core are the services an instance cannot do without: the new version stays only when they are healthy. The others (the readers of
// scans, the local models) only have to be running, since the first start of one may take long.
var core = []string{"backend", "frontend", "worker"}

// failure is an error with the word the interface has a sentence for.
type failure struct {
	code string
	err  error
}

func (f failure) Error() string { return f.code + ": " + f.err.Error() }
func (f failure) Unwrap() error { return f.err }

func fail(code string, format string, args ...any) error {
	return failure{code, fmt.Errorf(format, args...)}
}

// journal is what is needed to put everything back, written before each thing that would have to be. A runner that dies (the power went
// out) leaves it, and the next one goes on from it.
type journal struct {
	ID       string   `json:"id"`
	From     string   `json:"from"`
	To       string   `json:"to"`
	Services []string `json:"services"` // the ones that were running, to run again
	Added    []string `json:"added"`    // the ones the new version brings
	Writers  []string `json:"writers"`  // the ones stopped while the database is copied
	Replaced bool     `json:"replaced"` // whether the compose file is another
	Stopped  bool     `json:"stopped"`
	Switched bool     `json:"switched"`
	Stable   bool     `json:"stable"` // the new version works: from here on nothing goes back
	Database string   `json:"database"`
	DBUser   string   `json:"dbUser"`
	Attempts int      `json:"attempts"`
	Profiles []string `json:"profiles"` // of Compose, in use when it started
}

// Runner does one update.
type Runner struct {
	Install  Install
	Docker   Docker
	Exchange updates.Exchange
	Source   updates.Source
	// State is a folder only the updater sees. What it goes back to is kept here and not in the shared one: the API can write there, and
	// a compose file it could change would be a way from the API to the whole machine.
	State string
	// Main is the name of the compose file that is published with each version.
	Main string
	// Migrating is how long the API may take to be ready: it migrates the database when it starts, and a big one takes its time.
	Migrating time.Duration
	Starting  time.Duration
	Every     time.Duration

	p  project
	st updates.Status
	j  journal
}

func (r *Runner) init() {
	r.p = project{Install: r.Install, d: r.Docker}
	if r.Main == "" {
		r.Main = updates.ComposeAsset
	}
	if r.Migrating == 0 {
		r.Migrating = 45 * time.Minute
	}
	if r.Starting == 0 {
		r.Starting = 10 * time.Minute
	}
	if r.Every == 0 {
		r.Every = 3 * time.Second
	}
}

func (r *Runner) phase(name string) {
	log.Printf("update %s -> %s: %s", r.st.From, r.st.To, name)
	r.st.Phase = name
	if err := r.Exchange.SetStatus(r.st); err != nil {
		log.Println("cannot write the status:", err)
	}
}

func (r *Runner) end(state string, err error) {
	now := time.Now().UTC()
	r.st.State, r.st.FinishedAt, r.st.Phase = state, &now, ""
	var f failure
	if errors.As(err, &f) {
		r.st.Code, r.st.Detail = f.code, tail(f.err.Error(), 1500)
	} else if err != nil {
		r.st.Code, r.st.Detail = "other", tail(err.Error(), 1500)
	}
	log.Printf("update %s -> %s: %s %s %s", r.st.From, r.st.To, state, r.st.Code, r.st.Detail)
	if err := r.Exchange.SetStatus(r.st); err != nil {
		log.Println("cannot write the status:", err)
	}
}

func (r *Runner) file(name string) string { return filepath.Join(r.State, name) }

func (r *Runner) note() error {
	raw, err := json.MarshalIndent(r.j, "", "  ")
	if err != nil {
		return err
	}
	// On the disk before going on: it is for when the power goes out that it exists.
	tmp, err := os.OpenFile(r.file("."+journalFile), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = tmp.Write(raw)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), r.file(journalFile))
}

func (r *Runner) forget() {
	for _, f := range []string{journalFile, "." + journalFile, composeOld, composeNew} {
		os.Remove(r.file(f))
	}
}

// files are the compose files with the published one replaced.
func (r *Runner) files(main string) []string {
	out := slices.Clone(r.Install.Files)
	if i := r.mainFile(); i >= 0 && main != "" {
		out[i] = main
	}
	return out
}

func (r *Runner) mainFile() int {
	return slices.IndexFunc(r.Install.Files, func(f string) bool { return filepath.Base(f) == r.Main })
}

// Update goes to a version, and comes back if it does not work. How it went is in the status.
func (r *Runner) Update(ctx context.Context, id, version string) {
	r.init()
	r.st = updates.Status{ID: id, State: updates.Running, To: version, StartedAt: time.Now().UTC()}
	r.j = journal{ID: id, To: version}
	r.forget() // what an earlier one left is not about this one
	err := r.forward(ctx)
	if err == nil {
		r.finish(ctx)
		return
	}
	r.back(ctx, err)
}

// back undoes what was done, as far as it went.
func (r *Runner) back(ctx context.Context, cause error) {
	switch {
	case r.j.Switched:
		log.Println("going back:", cause)
		if err := r.rollback(ctx); err != nil {
			r.end(updates.Stuck, fail("rollback", "%v; it was going back because of: %v", err, cause))
			return
		}
		r.end(updates.RolledBack, cause)
	case r.j.Stopped:
		r.dropCopy(ctx)
		if err := r.resume(ctx); err != nil {
			r.end(updates.Stuck, fail("rollback", "%v; it stopped because of: %v", err, cause))
			return
		}
		r.end(updates.Failed, cause)
	default:
		r.end(updates.Failed, cause)
	}
	r.forget()
}

// Recover goes on from an update whose runner died.
func (r *Runner) Recover(ctx context.Context) {
	r.init()
	if st := r.Exchange.Status(); st != nil {
		r.st = *st
	}
	raw, err := os.ReadFile(r.file(journalFile))
	if errors.Is(err, os.ErrNotExist) {
		r.end(updates.Failed, fail("interrupted", "the update was interrupted before it changed anything"))
		r.forget()
		return
	}
	if err == nil {
		err = json.Unmarshal(raw, &r.j)
	}
	if err != nil {
		r.end(updates.Stuck, fail("rollback", "what the interrupted update had done cannot be read: %v", err))
		return
	}
	r.p.profiles = r.j.Profiles
	r.j.Attempts++
	if err := r.note(); err != nil || r.j.Attempts > maxAttempts {
		r.end(updates.Stuck, fail("rollback", "interrupted %d times (%v)", r.j.Attempts, err))
		return
	}
	if r.j.Stable {
		r.finish(ctx)
		return
	}
	r.phase("back")
	r.back(ctx, fail("interrupted", "the update was interrupted (did the server restart?)"))
}

func major(image string) string {
	if m := tagRe.FindStringSubmatch(image); m != nil {
		return m[1]
	}
	return image
}

func (r *Runner) forward(ctx context.Context) error {
	r.phase("checking")
	target, ok := updates.Parse(r.j.To)
	if !ok {
		return fail("version", "%q is not a version", r.j.To)
	}
	all, err := r.p.containers(ctx)
	if err != nil {
		return fail("docker", "%v", err)
	}
	var running []container
	for _, c := range all {
		if c.State.Running && !c.State.Restarting {
			running = append(running, c)
			r.j.Services = append(r.j.Services, c.service())
		}
	}
	slices.Sort(r.j.Services)
	r.j.Services = slices.Compact(r.j.Services)
	for _, s := range append([]string{"postgres"}, core...) {
		if !slices.Contains(r.j.Services, s) {
			return fail("not_healthy", "the service %s is not running", s)
		}
	}
	for _, c := range running {
		if c.service() == "backend" {
			_, tag, _ := ours(c.Config.Image)
			r.j.From, r.st.From = tag, tag
		}
		if slices.Contains(core, c.service()) && c.State.Health != nil && c.State.Health.Status != "healthy" {
			return fail("not_healthy", "the service %s is %s", c.service(), c.State.Health.Status)
		}
	}
	current, ok := updates.Parse(r.j.From)
	if !ok {
		return fail("not_numbered", "the API runs %q, which is not a published version", r.j.From)
	}
	if !target.Newer(current) {
		return fail("version", "%s is not newer than %s", target, current)
	}
	if r.j.Profiles, err = r.p.profilesInUse(ctx, running); err != nil {
		return fail("config", "%v", err)
	}
	r.p.profiles = r.j.Profiles
	old, err := r.p.config(ctx, r.Install.Files)
	if err != nil {
		return fail("config", "%v", err)
	}
	if why := differs(running, old); why != "" {
		return fail("config_differs", "%s", why)
	}

	releases, err := r.Source.Releases(ctx)
	if err != nil {
		return fail("release", "%v", err)
	}
	find := func(v string) (updates.Release, bool) {
		i := slices.IndexFunc(releases, func(x updates.Release) bool { return x.Version == v })
		if i < 0 {
			return updates.Release{}, false
		}
		return releases[i], true
	}
	next, ok := find(target.String())
	if !ok {
		return fail("release", "version %s is not published", target)
	}
	manifest, err := r.Source.Manifest(ctx, next)
	if err != nil {
		return fail("release", "%v", err)
	}
	if err := r.newCompose(ctx, find, next); err != nil {
		return err
	}

	after := r.Install.Files
	if r.j.Replaced {
		after = r.files(r.file(composeNew))
	}
	// The variable of the process wins over the file: the new version is read before anything is written.
	os.Setenv(versionVar, target.String())
	fresh, err := r.p.config(ctx, after)
	os.Unsetenv(versionVar)
	if err != nil {
		return fail("config", "%v", err)
	}
	if was, is := major(old.Services["postgres"].Image), major(fresh.Services["postgres"].Image); was != is {
		return fail("postgres", "the database goes from PostgreSQL %s to %s", was, is)
	}
	for name := range fresh.Services {
		if _, had := old.Services[name]; !had {
			r.j.Added = append(r.j.Added, name)
		}
	}
	slices.Sort(r.j.Added)
	db, user := old.Services["postgres"].Environment["POSTGRES_DB"], old.Services["postgres"].Environment["POSTGRES_USER"]
	if db == nil || user == nil {
		return fail("config", "the service postgres does not say its database")
	}
	r.j.Database, r.j.DBUser = *db, *user
	if err := r.space(ctx); err != nil {
		return err
	}

	r.phase("downloading")
	// Everything comes down while the instance is up: what is slow, and what fails when the disk is full, costs nobody anything.
	for _, s := range r.after() {
		svc, there := fresh.Services[s]
		if !there {
			continue
		}
		if name, _, mine := ours(svc.Image); mine {
			image, ok := manifest.Images[name]
			if !ok {
				return fail("release", "version %s has no image for %s", target, name)
			}
			// By digest: what runs is what was published, whatever a tag points at now. Compose finds it under the name it expects.
			if _, err := r.Docker.Run(ctx, "pull", "--quiet", image); err != nil {
				return fail("download", "%v", err)
			}
			if _, err := r.Docker.Run(ctx, "tag", image, svc.Image); err != nil {
				return fail("download", "%v", err)
			}
		} else if _, err := r.Docker.Run(ctx, "image", "inspect", svc.Image); err != nil {
			if _, err := r.Docker.Run(ctx, "pull", "--quiet", svc.Image); err != nil {
				return fail("download", "%v", err)
			}
		}
	}

	for _, s := range r.j.Services {
		if name, _, mine := ours(old.Services[s].Image); mine && name != "frontend" && name != "updater" {
			r.j.Writers = append(r.j.Writers, s)
		}
	}
	r.phase("backup")
	r.j.Stopped = true
	if err := r.note(); err != nil {
		return fail("other", "%v", err)
	}
	if _, err := r.p.compose(ctx, r.Install.Files, append([]string{"stop"}, r.j.Writers...)...); err != nil {
		return fail("docker", "%v", err)
	}
	if err := r.backup(ctx, old); err != nil {
		return err
	}
	if err := r.copyDatabase(ctx); err != nil {
		return err
	}

	r.phase("switching")
	if r.j.Replaced {
		raw, err := os.ReadFile(r.Install.Files[r.mainFile()])
		if err == nil {
			err = os.WriteFile(r.file(composeOld), raw, 0o644)
		}
		if err != nil {
			return fail("other", "%v", err)
		}
	}
	r.j.Switched = true
	if err := r.note(); err != nil {
		r.j.Switched = false
		return fail("other", "%v", err)
	}
	if r.j.Replaced {
		raw, err := os.ReadFile(r.file(composeNew))
		if err == nil {
			err = replace(r.Install.Files[r.mainFile()], raw)
		}
		if err != nil {
			return fail("other", "%v", err)
		}
	}
	if err := setVar(r.Install.EnvFile, versionVar, target.String()); err != nil {
		return fail("other", "%v", err)
	}
	if err := r.up(ctx, r.after(), target.String()); err != nil {
		return err
	}
	r.j.Stable = true
	return r.note()
}

// after are the services to run in the new version: the ones that ran, and the ones it brings.
func (r *Runner) after() []string {
	out := append(slices.Clone(r.j.Services), r.j.Added...)
	slices.Sort(out)
	return slices.Compact(out)
}

// newCompose decides what to do with the compose file. The published one changes between versions, and the one here may have been
// changed by whoever runs the instance: then it is theirs, and nothing is written over it.
func (r *Runner) newCompose(ctx context.Context, find func(string) (updates.Release, bool), next updates.Release) error {
	theirs, err := r.Source.Asset(ctx, next, updates.ComposeAsset)
	if err != nil {
		return fail("release", "%v", err)
	}
	i := r.mainFile()
	if i >= 0 {
		have, err := os.ReadFile(r.Install.Files[i])
		if err != nil {
			return fail("other", "%v", err)
		}
		if bytes.Equal(have, theirs) {
			return nil
		}
		if rel, ok := find(r.j.From); ok {
			mine, err := r.Source.Asset(ctx, rel, updates.ComposeAsset)
			if err != nil {
				return fail("release", "%v", err)
			}
			if bytes.Equal(mine, theirs) {
				return nil // the version changes nothing in it, whatever was changed here
			}
			if bytes.Equal(have, mine) {
				r.j.Replaced = true
				if err := os.WriteFile(r.file(composeNew), theirs, 0o644); err != nil {
					return fail("other", "%v", err)
				}
				return nil
			}
		}
	}
	return fail("compose_changed", "%s is not the one published with version %s", r.Main, r.j.From)
}

func (r *Runner) psql(ctx context.Context, sql string) (string, error) {
	pg, err := r.p.container(ctx, "postgres")
	if err != nil {
		return "", err
	}
	out, err := r.Docker.Run(ctx, "exec", pg.ID, "psql", "-U", r.j.DBUser, "-d", "postgres", "-v", "ON_ERROR_STOP=1", "-Atc", sql)
	return strings.TrimSpace(out), err
}

func ident(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }
func text(s string) string  { return `'` + strings.ReplaceAll(s, `'`, `''`) + `'` }

func (r *Runner) copyName() string {
	name := r.j.Database
	if len(name)+len(copySuffix) > 63 {
		name = name[:63-len(copySuffix)]
	}
	return name + copySuffix
}

// space checks that the copy of the database fits, before anything is stopped.
func (r *Runner) space(ctx context.Context) error {
	out, err := r.psql(ctx, `SELECT pg_database_size(`+text(r.j.Database)+`)`)
	if err != nil {
		return fail("docker", "%v", err)
	}
	size, err := strconv.ParseInt(out, 10, 64)
	if err != nil {
		return fail("docker", "the size of the database: %q", out)
	}
	pg, err := r.p.container(ctx, "postgres")
	if err != nil {
		return fail("docker", "%v", err)
	}
	df, err := r.Docker.Run(ctx, "exec", pg.ID, "df", "-Pk", "/var/lib/postgresql/data")
	lines := strings.Split(strings.TrimSpace(df), "\n")
	fields := strings.Fields(lines[len(lines)-1])
	if err != nil || len(fields) < 4 {
		return fail("docker", "the free space: %v %q", err, df)
	}
	free, _ := strconv.ParseInt(fields[3], 10, 64)
	// The copy, the package, and some room for the new version to migrate in.
	if need := size*2 + 512<<20; free*1024 < need {
		return fail("space", "%d MB free where the database is, and %d MB are needed", free/1024, need>>20)
	}
	return nil
}

var packageRe = regexp.MustCompile(`-> (\S+)`)

// backup makes a package with the version that is still here, and reads it back. It is what an owner restores by hand if they find a
// problem later; going back now uses the copy of the database, which keeps everyone signed in.
func (r *Runner) backup(ctx context.Context, c config) error {
	env := c.Services["backend"].Environment
	dir, pass := "/backups", ""
	if v := env["CODICE_BACKUP_DIR"]; v != nil && *v != "" {
		dir = *v
	}
	if v := env["CODICE_BACKUP_PASSPHRASE_FILE"]; v != nil {
		pass = *v
	}
	admin := func(args ...string) (string, error) {
		all := append([]string{"run", "--rm", "--no-deps", "-T", "backend", "codice-admin"}, args...)
		if pass != "" {
			all = append(all, "--passphrase-file", pass)
		}
		return r.p.compose(ctx, r.Install.Files, all...)
	}
	out, err := admin("backup", "--dir", dir)
	if err != nil {
		return fail("backup", "%v", err)
	}
	m := packageRe.FindStringSubmatch(out)
	if m == nil {
		return fail("backup", "the package was not named: %s", tail(out, 300))
	}
	if _, err := admin("verify-backup", m[1]); err != nil {
		return fail("backup", "%v", err)
	}
	r.st.Backup = m[1]
	return nil
}

func (r *Runner) copyDatabase(ctx context.Context) error {
	// Nothing of the Códice is connected any more; give the server a moment to notice.
	var who string
	for i := 0; i < 20; i++ {
		var err error
		who, err = r.psql(ctx, `SELECT string_agg(DISTINCT COALESCE(NULLIF(application_name, ''), usename), ', ') FROM pg_stat_activity
			WHERE datname = `+text(r.j.Database)+` AND backend_type = 'client backend'`)
		if err != nil {
			return fail("docker", "%v", err)
		}
		if who == "" {
			break
		}
		time.Sleep(r.Every / 3)
	}
	if who != "" {
		return fail("database_busy", "something else is connected to the database: %s", who)
	}
	if err := r.dropCopy(ctx); err != nil {
		return fail("docker", "%v", err)
	}
	if _, err := r.psql(ctx, `CREATE DATABASE `+ident(r.copyName())+` TEMPLATE `+ident(r.j.Database)); err != nil {
		return fail("copy", "%v", err)
	}
	return nil
}

func (r *Runner) dropCopy(ctx context.Context) error {
	if r.j.Database == "" {
		return nil
	}
	_, err := r.psql(ctx, `DROP DATABASE IF EXISTS `+ident(r.copyName())+` WITH (FORCE)`)
	return err
}

// restoreDatabase puts the copy in the place of the database the new version migrated. It can be run again from wherever it stopped.
func (r *Runner) restoreDatabase(ctx context.Context) error {
	there, err := r.psql(ctx, `SELECT count(*) FROM pg_database WHERE datname = `+text(r.copyName()))
	if err != nil {
		return err
	}
	if there == "0" {
		return nil // it is already back
	}
	if _, err := r.psql(ctx, `DROP DATABASE IF EXISTS `+ident(r.j.Database)+` WITH (FORCE)`); err != nil {
		return err
	}
	_, err = r.psql(ctx, `ALTER DATABASE `+ident(r.copyName())+` RENAME TO `+ident(r.j.Database))
	return err
}

// up starts the services in order and waits for each to be what it should. The API comes before the others and alone: while it migrates a
// big database it does not answer, which Docker calls unhealthy, and Compose would give up on it.
func (r *Runner) up(ctx context.Context, services []string, version string) error {
	files := r.Install.Files
	var first, rest []string
	for _, s := range services {
		switch s {
		case "postgres", "redis":
			first = append(first, s)
		case "backend":
		default:
			rest = append(rest, s)
		}
	}
	start := func(names ...string) error {
		if len(names) == 0 {
			return nil
		}
		if _, err := r.p.compose(ctx, files, append([]string{"up", "-d", "--no-build", "--no-deps"}, names...)...); err != nil {
			return fail("start", "%v", err)
		}
		return nil
	}
	if err := start(first...); err != nil {
		return err
	}
	if err := r.healthy(ctx, first, r.Starting); err != nil {
		return err
	}
	if err := start("backend"); err != nil {
		return err
	}
	r.phase(map[bool]string{false: "migrating", true: "back"}[version == r.j.From])
	if err := r.healthy(ctx, []string{"backend"}, r.Migrating); err != nil {
		return err
	}
	api, err := r.p.container(ctx, "backend")
	if err != nil {
		return fail("start", "%v", err)
	}
	if out, err := r.Docker.Run(ctx, "exec", api.ID, "wget", "-qO-", "http://127.0.0.1:8080/device/info"); err != nil || !strings.Contains(out, `"`+version+`"`) {
		return fail("start", "the API does not say it is version %s: %v %s", version, err, tail(out, 200))
	}
	if version != r.j.From {
		r.phase("starting")
	}
	if err := start(rest...); err != nil {
		return err
	}
	return r.healthy(ctx, rest, r.Starting)
}

// healthy waits until every service is well. One that keeps falling fails at once, with what it said last.
func (r *Runner) healthy(ctx context.Context, services []string, limit time.Duration) error {
	end := time.Now().Add(limit)
	for {
		all, err := r.p.containers(ctx)
		if err != nil {
			return fail("docker", "%v", err)
		}
		waiting := ""
		for _, s := range services {
			i := slices.IndexFunc(all, func(c container) bool { return c.service() == s })
			if i < 0 {
				return fail("start", "the service %s has no container", s)
			}
			c := all[i]
			if c.RestartCount >= 3 || c.State.Status == "exited" || c.State.Status == "dead" {
				out, _ := r.Docker.Run(ctx, "logs", "--tail", "12", c.ID)
				return fail("start", "the service %s does not stay up: %s", s, tail(out, 1000))
			}
			ok := c.State.Running && !c.State.Restarting
			if c.State.Health != nil && (slices.Contains(core, s) || s == "postgres" || s == "redis") {
				ok = ok && c.State.Health.Status == "healthy"
			}
			if !ok {
				waiting = s
			}
		}
		if waiting == "" {
			return nil
		}
		if time.Now().After(end) {
			return fail("start", "the service %s was not ready after %s", waiting, limit)
		}
		select {
		case <-ctx.Done():
			return fail("other", "%v", ctx.Err())
		case <-time.After(r.Every):
		}
	}
}

func (r *Runner) ids(ctx context.Context, services []string) ([]string, error) {
	all, err := r.p.containers(ctx)
	var out []string
	for _, c := range all {
		if slices.Contains(services, c.service()) {
			out = append(out, c.ID)
		}
	}
	return out, err
}

// rollback puts the old version back, with the database as it was when it was stopped.
func (r *Runner) rollback(ctx context.Context) error {
	r.phase("back")
	stop, err := r.ids(ctx, append(slices.Clone(r.j.Writers), r.j.Added...))
	if err != nil {
		return err
	}
	if len(stop) > 0 {
		if _, err := r.Docker.Run(ctx, append([]string{"stop"}, stop...)...); err != nil {
			return err
		}
	}
	if gone, err := r.ids(ctx, r.j.Added); err == nil && len(gone) > 0 {
		r.Docker.Run(ctx, append([]string{"rm", "-f"}, gone...)...)
	}
	if r.j.Replaced {
		raw, err := os.ReadFile(r.file(composeOld))
		if err != nil {
			return err
		}
		if err := replace(r.Install.Files[r.mainFile()], raw); err != nil {
			return err
		}
	}
	if err := setVar(r.Install.EnvFile, versionVar, r.j.From); err != nil {
		return err
	}
	if err := r.restoreDatabase(ctx); err != nil {
		return err
	}
	return r.up(ctx, r.j.Services, r.j.From)
}

// resume starts again what was stopped, when nothing had been changed.
func (r *Runner) resume(ctx context.Context) error {
	if err := r.up(ctx, r.j.Services, r.j.From); err != nil {
		return err
	}
	// The site keeps the address the API had, and a container that starts again may get another.
	site, err := r.ids(ctx, []string{"frontend"})
	if err != nil || len(site) == 0 {
		return err
	}
	if _, err := r.Docker.Run(ctx, append([]string{"restart"}, site...)...); err != nil {
		return err
	}
	return r.healthy(ctx, []string{"frontend"}, r.Starting)
}

// finish cleans up after a version that works: the copy of the database and the old images. What fails here only leaves something behind.
func (r *Runner) finish(ctx context.Context) {
	r.phase("cleaning")
	if err := r.dropCopy(ctx); err != nil {
		log.Println("the copy of the database stays:", err)
	}
	if out, err := r.Docker.Run(ctx, "image", "ls", "--format", "{{.Repository}}:{{.Tag}}"); err == nil {
		for _, image := range strings.Fields(out) {
			if _, tag, mine := ours(image); mine && tag == r.j.From {
				r.Docker.Run(ctx, "image", "rm", image)
			}
		}
	}
	r.end(updates.Succeeded, nil)
	r.forget()
}
