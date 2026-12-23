package updater

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/ocnaibill/codice/backend/internal/updates"
)

const (
	runnerLabel = "codice.updater.project"
	socketPath  = "/var/run/docker.sock"
)

// Server waits for requests and starts a runner for each.
type Server struct {
	Docker   Docker
	Exchange updates.Exchange
	State    string
	// Self is the container this runs in (its host name).
	Self string
	// UpdateURL is passed on to the runner, which is the one that talks to the network.
	UpdateURL string
}

// runner is the command that starts a container for one update: the same image, seeing the socket, the shared folder and the folders of the
// instance at the paths they have on the machine.
func (s Server) runner(me container, in Install, args ...string) ([]string, error) {
	from := map[string]string{}
	for _, m := range me.Mounts {
		from[m.Destination] = m.Source
		if m.Type == "volume" {
			from[m.Destination] = m.Name
		}
	}
	for _, need := range []string{socketPath, s.Exchange.Dir, s.State} {
		if from[need] == "" {
			return nil, fmt.Errorf("%s is not mounted", need)
		}
	}
	cmd := []string{"run", "-d", "--name", "codice-atualizacao-" + in.Project, "--label", runnerLabel + "=" + in.Project,
		"--log-opt", "max-size=5m",
		"-v", from[socketPath] + ":" + socketPath, "-v", from[s.Exchange.Dir] + ":" + s.Exchange.Dir, "-v", from[s.State] + ":" + s.State, "-w", in.Dir}
	// What this one was allowed to run with, the other needs too: inside an LXC, say, no container starts without apparmor=unconfined.
	opts := me.HostConfig.SecurityOpt
	if !slices.ContainsFunc(opts, func(o string) bool { return strings.HasPrefix(o, "no-new-privileges") }) {
		opts = append([]string{"no-new-privileges:true"}, opts...)
	}
	for _, o := range opts {
		cmd = append(cmd, "--security-opt", o)
	}
	for _, dir := range in.folders() {
		cmd = append(cmd, "-v", dir+":"+dir)
	}
	cmd = append(cmd, "-e", "CODICE_UPDATES_DIR="+s.Exchange.Dir, "-e", "CODICE_UPDATER_STATE="+s.State, "-e", "CODICE_UPDATE_URL="+s.UpdateURL, "-e", "CODICE_UPDATER_OF="+me.ID, me.Image, "codice-updater")
	return append(cmd, args...), nil
}

func (s Server) start(ctx context.Context, args ...string) error {
	list, err := inspect(ctx, s.Docker, s.Self)
	if err != nil {
		return err
	}
	in, err := installOf(list[0])
	if err != nil {
		return err
	}
	cmd, err := s.runner(list[0], in, args...)
	if err != nil {
		return err
	}
	// The one of the last update is kept until now, for its log.
	s.Docker.Run(ctx, "rm", "-f", "codice-atualizacao-"+in.Project)
	_, err = s.Docker.Run(ctx, cmd...)
	return err
}

func (s Server) working(ctx context.Context) (bool, error) {
	list, err := inspect(ctx, s.Docker, s.Self)
	if err != nil {
		return false, err
	}
	out, err := s.Docker.Run(ctx, "ps", "-q", "--filter", "label="+runnerLabel+"="+list[0].Config.Labels["com.docker.compose.project"])
	return strings.TrimSpace(out) != "", err
}

// Turn is one look: go on with an update whose runner is gone, or take a request.
func (s Server) Turn(ctx context.Context) error {
	if st := s.Exchange.Status(); st != nil && st.State == updates.Running {
		busy, err := s.working(ctx)
		if err != nil || busy {
			return err
		}
		// Read again: the runner may have ended between the two looks.
		if st = s.Exchange.Status(); st == nil || st.State != updates.Running {
			return nil
		}
		log.Println("an update was interrupted: going on from where it stopped")
		return s.start(ctx, "recover")
	}
	req, err := s.Exchange.Take()
	if err != nil || req == nil {
		return err
	}
	if _, ok := updates.Parse(req.Version); !ok || req.ID == "" {
		return fmt.Errorf("a request for %q was ignored", req.Version)
	}
	st := updates.Status{ID: req.ID, State: updates.Running, Phase: "checking", To: req.Version, StartedAt: time.Now().UTC()}
	if err := s.Exchange.SetStatus(st); err != nil {
		return err
	}
	if err := s.start(ctx, "run", req.ID, req.Version); err != nil {
		now := time.Now().UTC()
		st.State, st.Code, st.Detail, st.FinishedAt, st.Phase = updates.Failed, "docker", tail(err.Error(), 1500), &now, ""
		if werr := s.Exchange.SetStatus(st); werr != nil {
			return werr
		}
		return err
	}
	return nil
}

// Loop runs until the context ends.
func (s Server) Loop(ctx context.Context) {
	var signed time.Time
	for {
		if time.Since(signed) >= 15*time.Second {
			if _, err := inspect(ctx, s.Docker, s.Self); err != nil {
				log.Println("Docker does not answer:", err)
			} else if err := s.Exchange.SignOfLife(time.Now()); err != nil {
				log.Println("the shared folder cannot be written:", err)
			}
			signed = time.Now()
		}
		if err := s.Turn(ctx); err != nil {
			log.Println(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
	}
}

// InstallOf is where the instance of a container was made from.
func InstallOf(ctx context.Context, d Docker, id string) (Install, error) {
	list, err := inspect(ctx, d, id)
	if err != nil {
		return Install{}, err
	}
	return installOf(list[0])
}
