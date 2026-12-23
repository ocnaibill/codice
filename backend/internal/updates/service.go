package updates

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"time"

	"github.com/ocnaibill/codice/backend/internal/audit"
	"github.com/ocnaibill/codice/backend/internal/ownership"
)

const (
	settingsKey = "updates"
	foundKey    = "updates_found"
	outcomeKey  = "updates_outcome"
	checkEvery  = 24 * time.Hour
)

// Settings is what the owner chose. Asking for new versions is on until it is turned off; installing them alone is off until it is
// turned on (DEC-204).
type Settings struct {
	Check    bool   `json:"check"`
	Auto     bool   `json:"auto"`
	Hour     int    `json:"hour"`     // of the day, in Timezone, when an automatic update may start
	Timezone string `json:"timezone"` // the owner's, as their browser says it
}

func defaults() Settings { return Settings{Check: true, Hour: 4, Timezone: "UTC"} }

// Valid says whether the settings can be kept.
func (s Settings) Valid() bool {
	_, err := time.LoadLocation(s.Timezone)
	return err == nil && s.Timezone != "" && s.Timezone != "Local" && s.Hour >= 0 && s.Hour <= 23
}

// Found is the answer of the last time the versions were asked for.
type Found struct {
	At       time.Time `json:"at"`
	Releases []Release `json:"releases"`
	// Error is why the last time gave no answer; Releases is then what an earlier one did.
	Error   string    `json:"error,omitempty"`
	TriedAt time.Time `json:"triedAt"`
}

// Service is the API's side of the updates.
type Service struct {
	DB       *sql.DB
	Current  string
	Source   Source
	Exchange Exchange
	Now      func() time.Time
}

// Clock is the time this service goes by.
func (s *Service) Clock() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) load(ctx context.Context, key string, into any) error {
	var raw []byte
	err := s.DB.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = $1`, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, into)
}

type execer interface {
	ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error)
}

func save(ctx context.Context, db execer, key string, v any, by string) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `
		INSERT INTO settings (key, value, updated_by) VALUES ($1, $2::jsonb, NULLIF($3, '')::uuid)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_by = EXCLUDED.updated_by, updated_at = now()`, key, string(raw), by)
	return err
}

func (s *Service) Settings(ctx context.Context) (Settings, error) {
	out := defaults()
	err := s.load(ctx, settingsKey, &out)
	return out, err
}

// SetSettings keeps what the owner chose, and says so in the audit.
func (s *Service) SetSettings(ctx context.Context, v Settings, by string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := save(ctx, tx, settingsKey, v, by); err != nil {
		return err
	}
	if err := audit.Record(ctx, tx, by, "update.settings", "instance", "updates", map[string]any{"check": v.Check, "auto": v.Auto, "hour": v.Hour, "timezone": v.Timezone}); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Service) Found(ctx context.Context) (Found, error) {
	var f Found
	err := s.load(ctx, foundKey, &f)
	return f, err
}

// Check asks for the published versions now and keeps the answer. A failure keeps what was known, and says why.
func (s *Service) Check(ctx context.Context) (Found, error) {
	f, err := s.Found(ctx)
	if err != nil {
		return f, err
	}
	f.TriedAt = s.Clock().UTC()
	list, err := s.Source.Releases(ctx)
	if err != nil {
		f.Error = err.Error()
	} else {
		// What is kept is what comes after this version: the notes the owner has not read.
		f.At, f.Error, f.Releases = f.TriedAt, "", After(list, s.Current)
	}
	return f, save(ctx, s.DB, foundKey, f, "")
}

var (
	ErrNotReady    = errors.New("the updater is not running")
	ErrBusy        = errors.New("an update is already running")
	ErrNotNumbered = errors.New("this copy was built from the source, not from a published version")
	ErrUnknown     = errors.New("that version is not a newer published one")
)

// Busy says whether an update is running or waiting to start.
func (s *Service) Busy() bool {
	st := s.Exchange.Status()
	return s.Exchange.Pending() || (st != nil && st.State == Running)
}

// Request leaves the update to a version for the updater. `by` is the owner, or empty when it is the automatic one.
func (s *Service) Request(ctx context.Context, version, by string) error {
	if _, ok := Parse(s.Current); !ok {
		return ErrNotNumbered
	}
	f, err := s.Found(ctx)
	if err != nil {
		return err
	}
	known := false
	for _, r := range After(f.Releases, s.Current) {
		known = known || r.Version == version
	}
	switch {
	case !known:
		return ErrUnknown
	case !s.Exchange.Ready(s.Clock()):
		return ErrNotReady
	case s.Busy():
		return ErrBusy
	}
	id := make([]byte, 6)
	if _, err := rand.Read(id); err != nil {
		return err
	}
	r := Request{ID: hex.EncodeToString(id), Version: version, At: s.Clock().UTC()}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	details := map[string]any{"from": s.Current, "to": version, "automatic": by == ""}
	if err := audit.Record(ctx, tx, by, "update.requested", "instance", "updates", details); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return s.Exchange.Ask(r)
}

// RecordOutcome tells the audit and the owner how the last update ended, once. It is said by the version that is running afterwards: the
// new one, or the old one that came back, whose database does not know that anything was tried.
func (s *Service) RecordOutcome(ctx context.Context) error {
	st := s.Exchange.Status()
	if st == nil || st.State == Running {
		return nil
	}
	var last string
	if err := s.load(ctx, outcomeKey, &last); err != nil || last == st.ID {
		return err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	details := map[string]any{"from": st.From, "to": st.To}
	if err := audit.Record(ctx, tx, "", "update."+st.State, "instance", "updates", details); err != nil {
		return err
	}
	var owner string
	err = tx.QueryRowContext(ctx, `SELECT id FROM users WHERE role = 'owner' LIMIT 1`).Scan(&owner)
	if err == nil {
		// The last one is the news: an older one nobody dismissed would only pile up over it.
		if _, err = tx.ExecContext(ctx, `UPDATE security_notices SET acknowledged_at = now()
			WHERE user_id = $1 AND acknowledged_at IS NULL AND kind LIKE 'update\_%'`, owner); err == nil {
			err = ownership.Notice(ctx, tx, owner, "update_"+st.State, details)
		}
	} else if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	if err != nil {
		return err
	}
	if err := save(ctx, tx, outcomeKey, st.ID, ""); err != nil {
		return err
	}
	return tx.Commit()
}

// automatic is the version to install alone now, "" when there is none. It stays in the same major version, because the next one asks for
// the attention of whoever runs the instance; and a version that was tried and did not stay is not tried alone again.
func (s *Service) automatic(set Settings, f Found) string {
	now, ok := Parse(s.Current)
	loc, err := time.LoadLocation(set.Timezone)
	if !ok || !set.Auto || !set.Check || err != nil || s.Clock().In(loc).Hour() != set.Hour || !s.Exchange.Ready(s.Clock()) || s.Busy() {
		return ""
	}
	for _, r := range After(f.Releases, s.Current) {
		v, _ := Parse(r.Version)
		if v.Major != now.Major {
			continue
		}
		if st := s.Exchange.Status(); st != nil && st.To == r.Version && st.State != Succeeded {
			return ""
		}
		return r.Version
	}
	return ""
}

// Tick is one turn of the loop: note how an update ended, ask for versions when a day went by, and start an automatic one.
func (s *Service) Tick(ctx context.Context) error {
	if err := s.RecordOutcome(ctx); err != nil {
		return err
	}
	set, err := s.Settings(ctx)
	if err != nil || !set.Check {
		return err
	}
	f, err := s.Found(ctx)
	if err != nil {
		return err
	}
	if s.Clock().Sub(f.TriedAt) >= checkEvery {
		if f, err = s.Check(ctx); err != nil {
			return err
		}
	}
	if v := s.automatic(set, f); v != "" {
		return s.Request(ctx, v, "")
	}
	return nil
}

// Loop runs until the context ends.
func (s *Service) Loop(ctx context.Context) {
	timer := time.NewTimer(20 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		if err := s.Tick(ctx); err != nil {
			log.Println("updates:", err)
		}
		timer.Reset(5 * time.Minute)
	}
}
