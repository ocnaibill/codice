// Package updater replaces the containers of an instance with the ones of a new version, and puts the old ones back when the new ones do
// not work (DEC-204). It runs in a service of its own, off unless the owner turns it on, because it needs the socket of Docker, which is
// as good as root on the machine. It opens no port, and what it is asked is only a version: it finds it among the published ones by itself.
//
// Two programs in one image. `serve` stays up and waits for a request. The work is done by `run`, in a container made outside of the
// project for that one update, so that replacing the containers of the project, this service included, does not stop it halfway.
package updater

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Docker runs the command line of Docker.
type Docker interface {
	Run(ctx context.Context, args ...string) (string, error)
}

// CLI is the real one.
type CLI struct{}

func (CLI) Run(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "docker", args...)
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	if err := cmd.Run(); err != nil {
		return out.String(), fmt.Errorf("%w: %s", err, tail(errs.String()+out.String(), 1200))
	}
	return out.String(), nil
}

func tail(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		s = "…" + strings.ToValidUTF8(s[len(s)-n:], "")
	}
	return s
}

// container is what is read of `docker inspect`.
type container struct {
	ID           string `json:"Id"`
	RestartCount int
	Config       struct {
		Image  string
		Env    []string
		Labels map[string]string
	}
	State struct {
		Status     string
		Running    bool
		Restarting bool
		Health     *struct{ Status string }
	}
	HostConfig struct {
		PortBindings map[string][]struct{ HostPort string }
		SecurityOpt  []string
	}
	Mounts []struct {
		Type, Name, Source, Destination string
	}
	Image string
}

func (c container) service() string { return c.Config.Labels["com.docker.compose.service"] }

func inspect(ctx context.Context, d Docker, ids ...string) ([]container, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	out, err := d.Run(ctx, append([]string{"inspect", "--type", "container"}, ids...)...)
	if err != nil {
		return nil, err
	}
	var list []container
	return list, json.Unmarshal([]byte(out), &list)
}

// Install is where the instance was made from, as Compose wrote it on every container.
type Install struct {
	Project string
	Dir     string
	EnvFile string
	Files   []string
}

// installOf reads it from the labels of one container of the project.
func installOf(c container) (Install, error) {
	l := c.Config.Labels
	in := Install{Project: l["com.docker.compose.project"], Dir: l["com.docker.compose.project.working_dir"], EnvFile: l["com.docker.compose.project.environment_file"]}
	for _, f := range strings.Split(l["com.docker.compose.project.config_files"], ",") {
		if f == "" {
			continue
		}
		if !filepath.IsAbs(f) {
			f = filepath.Join(in.Dir, f)
		}
		in.Files = append(in.Files, f)
	}
	if in.Project == "" || !filepath.IsAbs(in.Dir) || len(in.Files) == 0 {
		return in, fmt.Errorf("this container was not made by Docker Compose from files on this machine")
	}
	if in.EnvFile == "" {
		in.EnvFile = filepath.Join(in.Dir, ".env")
	}
	if strings.Contains(in.EnvFile, ",") {
		return in, fmt.Errorf("the instance uses more than one environment file")
	}
	if !filepath.IsAbs(in.EnvFile) {
		in.EnvFile = filepath.Join(in.Dir, in.EnvFile)
	}
	return in, nil
}

// folders are the ones of the machine the work needs to see, each at the same path, since Compose resolves paths where it runs.
func (in Install) folders() []string {
	out := []string{in.Dir}
	for _, f := range append([]string{in.EnvFile}, in.Files...) {
		dir, seen := filepath.Dir(f), false
		for _, have := range out {
			if rel, err := filepath.Rel(have, dir); err == nil && rel != ".." && !strings.HasPrefix(rel, "../") {
				seen = true
			}
		}
		if !seen {
			out = append(out, dir)
		}
	}
	return out
}

// project is the instance as Docker has it.
type project struct {
	Install
	d Docker
	// profiles are the ones in use. Given on the command line they take the place of COMPOSE_PROFILES, so these are all of them.
	profiles []string
}

func (p project) compose(ctx context.Context, files []string, args ...string) (string, error) {
	all := []string{"compose", "-p", p.Project, "--project-directory", p.Dir, "--env-file", p.EnvFile}
	for _, f := range files {
		all = append(all, "-f", f)
	}
	for _, name := range p.profiles {
		all = append(all, "--profile", name)
	}
	return p.d.Run(ctx, append(all, args...)...)
}

// containers are the ones of the project, without the ones made for a single command.
func (p project) containers(ctx context.Context) ([]container, error) {
	out, err := p.d.Run(ctx, "ps", "-a", "-q", "--no-trunc", "--filter", "label=com.docker.compose.project="+p.Project, "--filter", "label=com.docker.compose.oneoff=False")
	if err != nil {
		return nil, err
	}
	return inspect(ctx, p.d, strings.Fields(out)...)
}

func (p project) container(ctx context.Context, service string) (container, error) {
	list, err := p.containers(ctx)
	if err != nil {
		return container{}, err
	}
	for _, c := range list {
		if c.service() == service {
			return c, nil
		}
	}
	return container{}, fmt.Errorf("the service %s has no container", service)
}

// config is what is read of `docker compose config`.
type config struct {
	Services map[string]struct {
		Image       string             `json:"image"`
		Profiles    []string           `json:"profiles"`
		Environment map[string]*string `json:"environment"`
		Ports       []struct {
			Target    int    `json:"target"`
			Published string `json:"published"`
			Protocol  string `json:"protocol"`
		} `json:"ports"`
	} `json:"services"`
}

func (p project) config(ctx context.Context, files []string) (config, error) {
	var c config
	out, err := p.compose(ctx, files, "config", "--format", "json")
	if err != nil {
		return c, err
	}
	return c, json.Unmarshal([]byte(out), &c)
}

// profilesInUse are the profiles of the environment file and the ones of what is running: a profile given on the command line
// (`--profile comic-ocr`) is written nowhere, and without it Compose would not know of the service.
func (p project) profilesInUse(ctx context.Context, running []container) ([]string, error) {
	p.profiles = nil
	base, err := p.config(ctx, p.Files)
	if err != nil {
		return nil, err
	}
	out, err := p.compose(ctx, p.Files, "config", "--profiles")
	if err != nil {
		return nil, err
	}
	var in []string
	for _, name := range strings.Fields(out) {
		one := p
		one.profiles = []string{name}
		c, err := one.config(ctx, p.Files)
		if err != nil {
			continue // one that is not in use may lack a file it needs, as the one of LDAP does
		}
		for service, s := range c.Services {
			_, on := base.Services[service]
			on = on || slices.ContainsFunc(running, func(r container) bool { return r.service() == service })
			if on && slices.Contains(s.Profiles, name) {
				in = append(in, name)
				break
			}
		}
	}
	slices.Sort(in)
	return in, nil
}

var (
	imageRe = regexp.MustCompile(`(?:^|/)codice-([a-z-]+):([^:/@]+)$`)
	tagRe   = regexp.MustCompile(`:(\d+)`)
)

// ours is the name of one of the images of the Códice ("backend") and its tag.
func ours(image string) (name, tag string, ok bool) {
	m := imageRe.FindStringSubmatch(image)
	if m == nil {
		return "", "", false
	}
	return m[1], m[2], true
}

// differs says why what is running is not what the files describe, "" when it is. An update started from there would change more than
// the version: a port or a password that was given on the command line, say, would be lost. The value is never in the answer.
func differs(running []container, c config) string {
	for _, r := range running {
		want, ok := c.Services[r.service()]
		if !ok {
			// It could not be started again after being stopped.
			return fmt.Sprintf("%s: it is running, and the files do not have it", r.service())
		}
		if _, _, mine := ours(r.Config.Image); !mine {
			continue
		}
		if want.Image != r.Config.Image {
			return fmt.Sprintf("%s: image %s, and the files say %s", r.service(), r.Config.Image, want.Image)
		}
		have := map[string]string{}
		for _, kv := range r.Config.Env {
			k, v, _ := strings.Cut(kv, "=")
			have[k] = v
		}
		for k, v := range want.Environment {
			if v == nil {
				continue
			}
			if got, ok := have[k]; !ok || got != strings.ReplaceAll(*v, "$$", "$") {
				return fmt.Sprintf("%s: the variable %s", r.service(), k)
			}
		}
		for _, port := range want.Ports {
			proto := port.Protocol
			if proto == "" {
				proto = "tcp"
			}
			bound := r.HostConfig.PortBindings[fmt.Sprintf("%d/%s", port.Target, proto)]
			if port.Published != "" && (len(bound) == 0 || bound[0].HostPort != port.Published) {
				return fmt.Sprintf("%s: the port %s", r.service(), port.Published)
			}
		}
	}
	return ""
}
