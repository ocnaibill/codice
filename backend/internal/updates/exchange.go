package updates

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// The files of the volume the API and the updater share. The API only ever writes the request; the updater writes the rest.
const (
	requestFile = "request.json"
	statusFile  = "status.json"
	aliveFile   = "alive.json"
)

// Request is what the API asks: a version, and nothing else that the updater would have to believe. The updater finds the version among
// the published ones by itself, and only ever goes to a newer one.
type Request struct {
	ID      string    `json:"id"`
	Version string    `json:"version"`
	At      time.Time `json:"at"`
}

// States of an update.
const (
	Running    = "running"
	Succeeded  = "succeeded"
	RolledBack = "rolled_back" // it failed after the switch, and everything is back as it was
	Failed     = "failed"      // it stopped before changing anything
	Stuck      = "stuck"       // it failed and could not go back by itself: someone has to look
)

// Status is how the last update is going, or how it ended. Code and Phase are words the interface has sentences for; Detail is what
// Docker said, for whoever looks after the server.
type Status struct {
	ID         string     `json:"id"`
	State      string     `json:"state"`
	Phase      string     `json:"phase,omitempty"`
	From       string     `json:"from"`
	To         string     `json:"to"`
	StartedAt  time.Time  `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	Code       string     `json:"code,omitempty"`
	Detail     string     `json:"detail,omitempty"`
	Backup     string     `json:"backup,omitempty"`
}

// Alive is the sign of life of the updater.
type Alive struct {
	At time.Time `json:"at"`
}

// aliveFor is how old the sign of life may be: the updater gives one every 15 seconds.
const aliveFor = time.Minute

// Exchange is the shared folder. An empty Dir is an installation without it.
type Exchange struct{ Dir string }

func (e Exchange) read(name string, into any) error {
	raw, err := os.ReadFile(filepath.Join(e.Dir, name))
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, into)
}

// write replaces a file in one step, so the other side never reads half of it.
func (e Exchange) write(name string, v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	// A new name each time: the other side can write here too, and must not be able to leave a link where this is about to write.
	tmp, err := os.CreateTemp(e.Dir, "."+name+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(raw)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), 0o644)
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(e.Dir, name))
}

// Ready says whether an updater is there to take a request.
func (e Exchange) Ready(now time.Time) bool {
	if e.Dir == "" {
		return false
	}
	var a Alive
	return e.read(aliveFile, &a) == nil && now.Sub(a.At) < aliveFor
}

func (e Exchange) SignOfLife(now time.Time) error { return e.write(aliveFile, Alive{At: now.UTC()}) }

// Status is the last update; nil when there was none.
func (e Exchange) Status() *Status {
	var s Status
	if e.Dir == "" || e.read(statusFile, &s) != nil || s.ID == "" {
		return nil
	}
	return &s
}

func (e Exchange) SetStatus(s Status) error { return e.write(statusFile, s) }

func (e Exchange) Ask(r Request) error { return e.write(requestFile, r) }

// Pending says whether a request is waiting to be taken.
func (e Exchange) Pending() bool {
	var r Request
	return e.Dir != "" && e.read(requestFile, &r) == nil
}

// Take reads the request and removes it: it is attempted once. Nil when there is none; one that cannot be read is thrown away.
func (e Exchange) Take() (*Request, error) {
	var r Request
	err := e.read(requestFile, &r)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	os.Remove(filepath.Join(e.Dir, requestFile))
	if err != nil {
		return nil, err
	}
	return &r, nil
}
