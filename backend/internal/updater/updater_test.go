package updater

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ocnaibill/codice/backend/internal/updates"
)

// fake is a machine with one instance: enough of Docker and PostgreSQL for the steps of an update to have consequences. The real ones
// are tried in a rehearsal on a machine (docs/Codice_Guia_de_Operacao.md, seção 12).
type fake struct {
	t         *testing.T
	in        Install
	running   map[string]string // service: image
	stopped   map[string]string
	databases map[string]string // name: who wrote it last
	broken    string            // the version whose API does not stay up
	fail      func(cmd string) error
	die       func(cmd string) bool // the machine goes off at this command
	free      int64
	env       string
	log       []string
	copied    bool
	envProfs  string // COMPOSE_PROFILES of the environment file
	writing   bool   // the reader of scans was up while the database was copied
}

// profiled are the services that belong to a profile, which here has the name of the service.
var profiled = map[string]string{"updater": "", "comic-ocr": "", "ldap": ""}

type off struct{}

func (f *fake) version() string {
	raw, _ := os.ReadFile(f.in.EnvFile)
	v := os.Getenv(versionVar)
	for _, line := range strings.Split(string(raw), "\n") {
		if x, ok := strings.CutPrefix(line, versionVar+"="); ok && v == "" {
			v = x
		}
	}
	return v
}

func (f *fake) images(files []string) map[string]string {
	v, out := f.version(), map[string]string{"postgres": "postgres:15-alpine", "redis": "redis:7-alpine"}
	raw, _ := os.ReadFile(files[0])
	for _, s := range []string{"backend", "frontend", "worker", "updater", "comic-ocr"} {
		out[s] = "reg/codice-" + s + ":" + v
	}
	out["ldap"] = "goauthentik/ldap:1"
	if strings.Contains(string(raw), "extra") {
		out["extra"] = "alpine:3"
	}
	if strings.Contains(string(raw), "pg16") {
		out["postgres"] = "postgres:16-alpine"
	}
	return out
}

func (f *fake) Run(_ context.Context, args ...string) (string, error) {
	cmd := strings.Join(args, " ")
	f.log = append(f.log, cmd)
	if f.die != nil && f.die(cmd) {
		panic(off{})
	}
	if f.fail != nil {
		if err := f.fail(cmd); err != nil {
			return "", err
		}
	}
	switch {
	case args[0] == "ps":
		var ids []string
		for s := range f.running {
			ids = append(ids, s)
		}
		for s := range f.stopped {
			ids = append(ids, s)
		}
		return strings.Join(ids, "\n"), nil
	case args[0] == "inspect":
		var out []map[string]any
		for _, id := range args[3:] {
			image, up := f.running[id]
			if !up {
				image = f.stopped[id]
			}
			state := map[string]any{"Running": up, "Status": map[bool]string{true: "running", false: "exited"}[up]}
			if up {
				state["Health"] = map[string]any{"Status": "healthy"}
			}
			restarts := 0
			if id == "backend" && strings.HasSuffix(image, ":"+f.broken) {
				restarts = 5
				f.databases["codice_db"] = "broken"
			} else if id == "backend" && up {
				_, v, _ := ours(image)
				f.databases["codice_db"] = v
			}
			out = append(out, map[string]any{"Id": id, "RestartCount": restarts, "State": state,
				"Config": map[string]any{"Image": image, "Env": []string{"A=" + f.env}, "Labels": map[string]string{"com.docker.compose.service": id}}})
		}
		raw, _ := json.Marshal(out)
		return string(raw), nil
	case args[0] == "stop":
		for _, id := range args[1:] {
			if image, ok := f.running[id]; ok {
				f.stopped[id] = image
				delete(f.running, id)
			}
		}
	case args[0] == "rm":
		for _, id := range args[2:] {
			delete(f.running, id)
			delete(f.stopped, id)
		}
	case args[0] == "exec" && args[2] == "psql":
		return f.sql(args[len(args)-1])
	case args[0] == "exec" && args[2] == "df":
		return fmt.Sprintf("Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/x 1 1 %d 1%% /x", f.free), nil
	case args[0] == "exec" && args[2] == "wget":
		_, v, _ := ours(f.running["backend"])
		return `{"version":"` + v + `"}`, nil
	case args[0] == "compose":
		return f.compose(args[1:])
	}
	return "", nil
}

func (f *fake) sql(q string) (string, error) {
	name := func(after string) string {
		_, rest, _ := strings.Cut(q, after)
		return strings.Split(rest, `"`)[1]
	}
	switch {
	case strings.Contains(q, "pg_database_size"):
		return "1000000", nil
	case strings.Contains(q, "pg_stat_activity"):
		if _, up := f.running["backend"]; up {
			return "codice", nil
		}
		return "", nil
	case strings.HasPrefix(q, "CREATE DATABASE"):
		f.databases[name("CREATE DATABASE")] = f.databases[name("TEMPLATE")]
		f.copied = true
		_, f.writing = f.running["comic-ocr"]
	case strings.HasPrefix(q, "DROP DATABASE"):
		delete(f.databases, name("IF EXISTS"))
	case strings.HasPrefix(q, "ALTER DATABASE"):
		f.databases[name("RENAME TO")] = f.databases[name("ALTER DATABASE")]
		delete(f.databases, name("ALTER DATABASE"))
	case strings.Contains(q, "FROM pg_database"):
		if _, ok := f.databases[strings.Split(q, "'")[1]]; ok {
			return "1", nil
		}
		return "0", nil
	}
	return "", nil
}

func (f *fake) compose(args []string) (string, error) {
	var files []string
	profiles := strings.Split(f.envProfs, ",")
	given := false
	for len(args) > 1 && strings.HasPrefix(args[0], "-") {
		if args[0] == "-f" {
			files = append(files, args[1])
		}
		if args[0] == "--profile" {
			if !given {
				profiles, given = nil, true
			}
			profiles = append(profiles, args[1])
		}
		args = args[2:]
	}
	images := f.images(files)
	for s := range profiled {
		if !slices.Contains(profiles, s) {
			delete(images, s)
		}
	}
	switch args[0] {
	case "config":
		if args[1] == "--profiles" {
			return "comic-ocr\nldap\nupdater\n", nil
		}
		if _, up := f.running["ldap"]; slices.Contains(profiles, "ldap") && !up {
			return "", errors.New("env file ldap/outpost.env not found")
		}
		out := map[string]any{}
		for s, image := range images {
			env := map[string]any{"A": "x"}
			if s == "postgres" {
				env = map[string]any{"POSTGRES_DB": "codice_db", "POSTGRES_USER": "u"}
			}
			out[s] = map[string]any{"image": image, "environment": env}
			if _, ok := profiled[s]; ok {
				out[s] = map[string]any{"image": image, "environment": env, "profiles": []string{s}}
			}
		}
		raw, _ := json.Marshal(map[string]any{"services": out})
		return string(raw), nil
	case "stop":
		return f.Run(context.Background(), args...)
	case "run":
		if slices.Contains(args, "backup") {
			return "package written -> /backups/a.tar", nil
		}
	case "up":
		for _, s := range args[4:] {
			if images[s] == "" {
				return "", errors.New("no such service: " + s)
			}
			f.running[s] = images[s]
			delete(f.stopped, s)
		}
	}
	return "", nil
}

const (
	composeV1 = "one\n"
	composeV2 = "two, with extra\n"
)

type world struct {
	*fake
	r       *Runner
	compose map[string]string // published, by version
	digest  string
}

func newWorld(t *testing.T) *world {
	dir := t.TempDir()
	in := Install{Project: "p", Dir: dir, EnvFile: filepath.Join(dir, ".env"), Files: []string{filepath.Join(dir, updates.ComposeAsset)}}
	os.WriteFile(in.EnvFile, []byte("SECRET=s\nCODICE_VERSION=1.0.0\nLAST=1\n"), 0o600)
	os.WriteFile(in.Files[0], []byte(composeV1), 0o644)
	f := &fake{t: t, in: in, stopped: map[string]string{}, running: map[string]string{"postgres": "postgres:15-alpine", "redis": "redis:7-alpine"},
		databases: map[string]string{"codice_db": "1.0.0"}, free: 10 << 20, env: "x"}
	for _, s := range []string{"backend", "frontend", "worker"} {
		f.running[s] = "reg/codice-" + s + ":1.0.0"
	}
	w := &world{fake: f, compose: map[string]string{"1.0.0": composeV1, "1.1.0": composeV2}, digest: "@sha256:abc"}
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/releases" {
			var list []map[string]any
			for v := range w.compose {
				list = append(list, map[string]any{"tag_name": "v" + v, "assets": []map[string]string{
					{"name": updates.ManifestAsset, "browser_download_url": srv.URL + "/" + v + "/m"}, {"name": updates.ComposeAsset, "browser_download_url": srv.URL + "/" + v + "/c"}}})
			}
			json.NewEncoder(rw).Encode(list)
			return
		}
		v := strings.Split(r.URL.Path, "/")[1]
		if strings.HasSuffix(r.URL.Path, "/c") {
			rw.Write([]byte(w.compose[v]))
			return
		}
		images := map[string]string{}
		for _, s := range []string{"backend", "frontend", "worker", "updater", "comic-ocr"} {
			images[s] = "pub/codice-" + s + w.digest
		}
		json.NewEncoder(rw).Encode(map[string]any{"version": v, "images": images})
	}))
	t.Cleanup(srv.Close)
	w.r = w.runner(srv.URL, updates.Exchange{Dir: t.TempDir()}, t.TempDir())
	return w
}

func (w *world) runner(url string, x updates.Exchange, state string) *Runner {
	return &Runner{Install: w.in, Docker: w.fake, Exchange: x, State: state, Source: updates.Source{URL: url}, Every: time.Millisecond, Starting: 50 * time.Millisecond, Migrating: 50 * time.Millisecond}
}

// again is another runner over the same folders: what comes after one that died.
func (w *world) again() *Runner {
	w.die = nil
	return w.runner(w.r.Source.URL, w.r.Exchange, w.r.State)
}

func (w *world) file(path string) string { raw, _ := os.ReadFile(path); return string(raw) }

// asBefore checks that the instance is the one from before the update.
func (w *world) asBefore(state, code string) {
	w.t.Helper()
	st := w.r.Exchange.Status()
	if st == nil || st.State != state || st.Code != code || st.FinishedAt == nil {
		w.t.Errorf("status %+v, want %s %s", st, state, code)
	}
	for _, s := range []string{"backend", "frontend", "worker"} {
		if w.running[s] != "reg/codice-"+s+":1.0.0" {
			w.t.Errorf("%s runs %q", s, w.running[s])
		}
	}
	if _, there := w.running["extra"]; there {
		w.t.Error("a service of the new version stays")
	}
	if w.file(w.in.Files[0]) != composeV1 || w.file(w.in.EnvFile) != "SECRET=s\nCODICE_VERSION=1.0.0\nLAST=1\n" {
		w.t.Error("the files are not as they were")
	}
	if w.databases["codice_db"] != "1.0.0" || len(w.databases) != 1 {
		w.t.Errorf("databases: %v", w.databases)
	}
	if left, _ := os.ReadDir(w.r.State); len(left) != 0 {
		w.t.Errorf("left behind: %v", left)
	}
}

func (w *world) first(prefix string) int {
	return slices.IndexFunc(w.log, func(c string) bool { return strings.Contains(c, prefix) })
}

func TestUpdate_GoesToTheNewVersion(t *testing.T) {
	w := newWorld(t)
	w.r.Update(context.Background(), "id1", "1.1.0")
	st := w.r.Exchange.Status()
	if st.State != updates.Succeeded || st.From != "1.0.0" || st.To != "1.1.0" || st.ID != "id1" || st.Backup != "/backups/a.tar" {
		t.Fatalf("%+v", st)
	}
	if w.running["backend"] != "reg/codice-backend:1.1.0" || w.running["extra"] == "" {
		t.Errorf("running: %v", w.running)
	}
	if _, there := w.running["updater"]; there {
		t.Error("started a service the owner does not use")
	}
	if w.file(w.in.EnvFile) != "SECRET=s\nCODICE_VERSION=1.1.0\nLAST=1\n" || w.file(w.in.Files[0]) != composeV2 {
		t.Error("the files were not changed")
	}
	if info, _ := os.Stat(w.in.EnvFile); info.Mode().Perm() != 0o600 {
		t.Errorf("the environment file can now be read by others: %v", info.Mode())
	}
	if len(w.databases) != 1 || !w.copied {
		t.Errorf("databases: %v", w.databases)
	}
	// Everything is downloaded, by digest, before anything stops; the backup and the copy come after the writers stop.
	order := []int{w.first("pull --quiet pub/codice-worker@sha256:abc"), w.first("stop backend"), w.first("codice-admin backup"), w.first("verify-backup /backups/a.tar"), w.first("CREATE DATABASE"), w.first("up -d")}
	if !slices.IsSorted(order) || order[0] < 0 {
		t.Errorf("order: %v", order)
	}
}

// Services turned on with --profile on the command line, or by COMPOSE_PROFILES, are part of the instance; the others stay out.
func TestUpdate_ServicesOfAProfileAreCounted(t *testing.T) {
	for _, broken := range []string{"", "1.1.0"} {
		w := newWorld(t)
		w.broken, w.envProfs = broken, "updater"
		w.running["updater"] = "reg/codice-updater:1.0.0"
		w.running["comic-ocr"] = "reg/codice-comic-ocr:1.0.0" // --profile comic-ocr, written nowhere
		w.r.Update(context.Background(), "id1", "1.1.0")
		want, state := "1.1.0", updates.Succeeded
		if broken != "" {
			want, state = "1.0.0", updates.RolledBack
		}
		if st := w.r.Exchange.Status(); st.State != state {
			t.Fatalf("%+v", st)
		}
		for _, s := range []string{"comic-ocr", "updater"} {
			if w.running[s] != "reg/codice-"+s+":"+want {
				t.Errorf("%s runs %q, want %s", s, w.running[s], want)
			}
		}
		if w.writing {
			t.Error("the reader of scans was up while the database was copied")
		}
		if w.first("pull --quiet pub/codice-comic-ocr@sha256:abc") < 0 {
			t.Error("the image of the profile was not the published one")
		}
		if _, there := w.running["ldap"]; there {
			t.Error("started a profile nobody uses")
		}
	}
}

func TestUpdate_ComesBackWhenTheNewVersionDoesNotWork(t *testing.T) {
	w := newWorld(t)
	w.broken = "1.1.0"
	w.r.Update(context.Background(), "id1", "1.1.0")
	w.asBefore(updates.RolledBack, "start")
}

func TestUpdate_RefusesBeforeTouchingAnything(t *testing.T) {
	for name, c := range map[string]struct {
		code    string
		version string
		change  func(*world)
	}{
		"not newer":            {"version", "1.0.0", nil},
		"not a version":        {"version", "latest", nil},
		"not published":        {"release", "1.5.0", nil},
		"no digest":            {"release", "1.1.0", func(w *world) { w.digest = ":1.1.0" }},
		"another PostgreSQL":   {"postgres", "1.1.0", func(w *world) { w.compose["1.1.0"] = "pg16" }},
		"no space":             {"space", "1.1.0", func(w *world) { w.free = 1000 }},
		"given on the command": {"config_differs", "1.1.0", func(w *world) { w.env = "other-secret" }},
		"not in the files":     {"config_differs", "1.1.0", func(w *world) { w.running["old-one"] = "x:1" }},
		"the site is down":     {"not_healthy", "1.1.0", func(w *world) { delete(w.running, "frontend") }},
		"no network": {"download", "1.1.0", func(w *world) {
			w.fail = func(cmd string) error {
				if strings.HasPrefix(cmd, "pull") {
					return errors.New("no route")
				}
				return nil
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			if c.change != nil {
				c.change(w)
			}
			w.r.Update(context.Background(), "id1", c.version)
			st := w.r.Exchange.Status()
			if st.State != updates.Failed || st.Code != c.code {
				t.Errorf("%+v, want %s", st, c.code)
			}
			if strings.Contains(st.Detail, "other-secret") {
				t.Error("the value of a variable is in the status")
			}
			if i := slices.IndexFunc(w.log, func(cmd string) bool {
				return strings.Contains(cmd, " stop ") || strings.Contains(cmd, " up ") || strings.Contains(cmd, "CREATE")
			}); i >= 0 {
				t.Errorf("it had already done: %s", w.log[i])
			}
			if w.file(w.in.Files[0]) != composeV1 {
				t.Error("the compose file changed")
			}
		})
	}
}

func TestUpdate_AComposeFileChangedByHandIsNotWrittenOver(t *testing.T) {
	w := newWorld(t)
	os.WriteFile(w.in.Files[0], []byte("mine\n"), 0o644)
	w.r.Update(context.Background(), "id1", "1.1.0")
	if st := w.r.Exchange.Status(); st.State != updates.Failed || st.Code != "compose_changed" || w.file(w.in.Files[0]) != "mine\n" {
		t.Errorf("%+v", st)
	}
	// When the version changes nothing in the file, the change of the owner is no obstacle, and stays.
	w = newWorld(t)
	w.compose["1.1.0"] = composeV1
	os.WriteFile(w.in.Files[0], []byte("mine\n"), 0o644)
	w.r.Update(context.Background(), "id1", "1.1.0")
	if st := w.r.Exchange.Status(); st.State != updates.Succeeded || w.file(w.in.Files[0]) != "mine\n" {
		t.Errorf("%+v", st)
	}
}

func TestUpdate_AFailureAfterTheServicesStoppedStartsThemAgain(t *testing.T) {
	for code, at := range map[string]string{"backup": "codice-admin backup", "copy": "CREATE DATABASE"} {
		w := newWorld(t)
		w.fail = func(cmd string) error {
			if strings.Contains(cmd, at) {
				return errors.New("boom")
			}
			return nil
		}
		w.r.Update(context.Background(), "id1", "1.1.0")
		w.asBefore(updates.Failed, code)
	}
}

func TestUpdate_SaysSoWhenItCannotComeBack(t *testing.T) {
	w := newWorld(t)
	w.broken = "1.1.0"
	w.fail = func(cmd string) error {
		if strings.Contains(cmd, "RENAME") {
			return errors.New("boom")
		}
		return nil
	}
	w.r.Update(context.Background(), "id1", "1.1.0")
	st := w.r.Exchange.Status()
	if st.State != updates.Stuck || st.Code != "rollback" || !strings.Contains(st.Detail, "boom") {
		t.Errorf("%+v", st)
	}
	if left, _ := os.ReadDir(w.r.State); len(left) == 0 {
		t.Error("what is needed to go back by hand was thrown away")
	}
	if _, kept := w.databases["codice_db"+copySuffix]; !kept {
		t.Error("the copy of the database was thrown away")
	}
}

// The machine goes off at every command of an update, one at a time: whatever the moment, what comes after it ends with an instance that
// is entirely the old version or entirely the new one.
func TestRecover_FromAnyMoment(t *testing.T) {
	for _, broken := range []string{"", "1.1.0"} {
		w := newWorld(t)
		w.broken = broken
		w.r.Update(context.Background(), "id1", "1.1.0")
		total := len(w.log)
		if total < 20 {
			t.Fatalf("only %d commands", total)
		}
		for at := 1; at <= total; at++ {
			w := newWorld(t)
			w.broken = broken
			n := 0
			w.die = func(string) bool { n++; return n == at }
			func() {
				defer func() {
					if p := recover(); p != nil {
						if _, ok := p.(off); !ok {
							panic(p)
						}
					}
				}()
				w.r.Update(context.Background(), "id1", "1.1.0")
			}()
			os.Unsetenv(versionVar)
			if st := w.r.Exchange.Status(); st.State != updates.Running {
				continue // the runs are not all of the same length
			}
			w.again().Recover(context.Background())
			st := w.r.Exchange.Status()
			if st.State == updates.Succeeded && broken == "" {
				if w.running["backend"] != "reg/codice-backend:1.1.0" || len(w.databases) != 1 || w.file(w.in.Files[0]) != composeV2 {
					t.Errorf("off at %d (%s): half new: %v %v", at, w.log[at-1], w.running, w.databases)
				}
				continue
			}
			w.asBefore(st.State, "interrupted")
			if st.State != updates.Failed && st.State != updates.RolledBack || t.Failed() {
				t.Fatalf("off at %d (%s): %+v", at, w.log[at-1], st)
			}
		}
	}
}

func TestRecover_GivesUpAfterAFewTimes(t *testing.T) {
	w := newWorld(t)
	w.r.Exchange.SetStatus(updates.Status{ID: "a", State: updates.Running, From: "1.0.0", To: "1.1.0"})
	raw, _ := json.Marshal(journal{ID: "a", From: "1.0.0", To: "1.1.0", Stopped: true, Attempts: maxAttempts})
	os.WriteFile(filepath.Join(w.r.State, journalFile), raw, 0o600)
	w.again().Recover(context.Background())
	if st := w.r.Exchange.Status(); st.State != updates.Stuck {
		t.Errorf("%+v", st)
	}
}

func TestRecover_DoesNotGuess(t *testing.T) {
	w := newWorld(t)
	w.r.Exchange.SetStatus(updates.Status{ID: "a", State: updates.Running, From: "1.0.0", To: "1.1.0"})
	os.WriteFile(filepath.Join(w.r.State, journalFile), nil, 0o600)
	w.again().Recover(context.Background())
	if st := w.r.Exchange.Status(); st.State != updates.Stuck {
		t.Errorf("a journal that cannot be read: %+v", st)
	}
	// The journal of an earlier update, left behind, says nothing about one that stopped at its start.
	raw, _ := json.Marshal(journal{ID: "old", From: "0.9.0", To: "1.0.0", Stable: true})
	os.WriteFile(filepath.Join(w.r.State, journalFile), raw, 0o600)
	w.die = func(string) bool { return true }
	func() {
		defer func() { recover() }()
		w.r.Update(context.Background(), "b", "1.1.0")
	}()
	w.again().Recover(context.Background())
	if st := w.r.Exchange.Status(); st.ID != "b" || st.State != updates.Failed {
		t.Errorf("%+v", st)
	}
}

func TestWithVar(t *testing.T) {
	for in, want := range map[string]string{
		"":                     "V=2\n",
		"A=1":                  "A=1\nV=2\n",
		"V=1\nA=1\n":           "V=2\nA=1\n",
		"#V=0\n export V=1\n":  "#V=0\nV=2\n",
		"V=0\nV=1\nVV=3\n":     "V=0\nV=2\nVV=3\n",
		"P='a=b # c'\r\nV = 1": "P='a=b # c'\r\nV=2",
	} {
		if got := withVar(in, "V", "2"); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestInstallOf(t *testing.T) {
	var c container
	c.Config.Labels = map[string]string{"com.docker.compose.project": "p", "com.docker.compose.project.working_dir": "/srv/codice", "com.docker.compose.project.config_files": "/srv/codice/docker-compose.full.yml,/etc/codice/extra.yml"}
	in, err := installOf(c)
	if err != nil || in.EnvFile != "/srv/codice/.env" || !slices.Equal(in.folders(), []string{"/srv/codice", "/etc/codice"}) {
		t.Errorf("%+v %v", in, err)
	}
	c.Config.Labels = map[string]string{}
	if _, err := installOf(c); err == nil {
		t.Error("a container that is not of Compose was accepted")
	}
}

func TestServer_TheRunnerIsAllowedWhatTheServiceIs(t *testing.T) {
	in := Install{Project: "p", Dir: "/srv/codice", EnvFile: "/srv/codice/.env", Files: []string{"/srv/codice/a.yml"}}
	for want, opts := range map[string][]string{
		"--security-opt no-new-privileges:true":                                    nil,
		"--security-opt no-new-privileges:true --security-opt apparmor=unconfined": {"no-new-privileges:true", "apparmor=unconfined"},
		"--security-opt no-new-privileges:true --security-opt label=disable":       {"label=disable"},
	} {
		me := mustOne(t, &recorder{})
		me.HostConfig.SecurityOpt = opts
		cmd, err := Server{Exchange: updates.Exchange{Dir: "/updates"}, State: "/state"}.runner(me, in, "run")
		got := strings.Join(cmd, " ")
		if err != nil || !strings.Contains(got, want) || strings.Count(got, "--security-opt") != strings.Count(want, "--security-opt") {
			t.Errorf("%v: %s %v", opts, got, err)
		}
	}
}

type recorder struct {
	Docker
	started []string
	busy    bool
}

func (r *recorder) Run(_ context.Context, args ...string) (string, error) {
	switch args[0] {
	case "inspect":
		return `[{"Id":"me","Image":"sha256:img","Config":{"Labels":{"com.docker.compose.project":"p","com.docker.compose.project.working_dir":"/srv/codice","com.docker.compose.project.config_files":"/srv/codice/docker-compose.full.yml"}},
			"Mounts":[{"Type":"bind","Source":"/run/user/1/docker.sock","Destination":"/var/run/docker.sock"},{"Type":"volume","Name":"p_updates","Source":"/x","Destination":"/updates"},{"Type":"volume","Name":"p_state","Source":"/y","Destination":"/state"}]}]`, nil
	case "ps":
		return map[bool]string{true: "abc\n", false: ""}[r.busy], nil
	case "run":
		r.started = append(r.started, strings.Join(args, " "))
	}
	return "", nil
}

func TestServer_StartsOneRunnerAndPicksUpAnInterruptedOne(t *testing.T) {
	d := &recorder{}
	x := updates.Exchange{Dir: t.TempDir()}
	s := Server{Docker: d, Exchange: x, State: "/state", Self: "me"}
	ctx := context.Background()
	if err := s.Turn(ctx); err != nil || len(d.started) != 0 {
		t.Fatal(err, d.started)
	}
	x.Ask(updates.Request{ID: "a", Version: "1.1.0; rm -rf /"})
	if err := s.Turn(ctx); err == nil || len(d.started) != 0 || x.Status() != nil {
		t.Fatal("a request that is not a version was taken", d.started)
	}
	// The folder of this test is not one of the mounts: the failure is said in the status, for the interface.
	x.Ask(updates.Request{ID: "a", Version: "1.1.0"})
	if err := s.Turn(ctx); err == nil || x.Status() == nil || x.Status().State != updates.Failed {
		t.Fatal("a runner that does not start should be said", x.Status())
	}
	cmd, err := Server{Docker: d, Exchange: updates.Exchange{Dir: "/updates"}, State: "/state", Self: "me"}.runner(mustOne(t, d), Install{Project: "p", Dir: "/srv/codice", EnvFile: "/srv/codice/.env", Files: []string{"/srv/codice/a.yml"}}, "run", "a", "1.1.0")
	got := strings.Join(cmd, " ")
	if err != nil || !strings.HasSuffix(got, "sha256:img codice-updater run a 1.1.0") {
		t.Fatal(got, err)
	}
	for _, want := range []string{"-v /run/user/1/docker.sock:/var/run/docker.sock", "-v p_updates:/updates", "-v p_state:/state", "-v /srv/codice:/srv/codice", "CODICE_UPDATER_OF=me"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q is not in %s", want, got)
		}
	}
}

func mustOne(t *testing.T, d Docker) container {
	list, err := inspect(context.Background(), d, "me")
	if err != nil {
		t.Fatal(err)
	}
	return list[0]
}
