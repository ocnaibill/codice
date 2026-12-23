package updates_test

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ocnaibill/codice/backend/internal/database"
	"github.com/ocnaibill/codice/backend/internal/testdb"
	"github.com/ocnaibill/codice/backend/internal/updates"
)

func TestParse_OnlyAPublishedVersionIsOne(t *testing.T) {
	for _, bad := range []string{"", "dev", "3719ebb", "v1.0.0", "1.0", "1.0.0-rc1", "01.0.0", "1.0.0 ", "1.0.0\n", "9999999.0.0"} {
		if _, ok := updates.Parse(bad); ok {
			t.Errorf("%q was read as a version", bad)
		}
	}
	order := []string{"0.9.9", "1.0.0", "1.0.10", "1.2.0", "1.10.0", "2.0.0"}
	for i := 1; i < len(order); i++ {
		a, _ := updates.Parse(order[i-1])
		b, _ := updates.Parse(order[i])
		if !b.Newer(a) || a.Newer(b) || a.Newer(a) {
			t.Errorf("%s should come after %s", b, a)
		}
	}
}

// github is a list of releases as GitHub answers it, with what must not be shown among them.
func github(t *testing.T, status *int, seen *http.Header) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if seen != nil {
			*seen = r.Header.Clone()
		}
		if *status != http.StatusOK {
			w.WriteHeader(*status)
			return
		}
		w.Write([]byte(`[
			{"tag_name":"v1.0.0","published_at":"2027-01-01T00:00:00Z","body":"primeira"},
			{"tag_name":"v2.0.0","body":"grande"},
			{"tag_name":"v1.10.0","body":" dez \n"},
			{"tag_name":"v1.2.0","body":"dois"},
			{"tag_name":"v3.0.0","draft":true},
			{"tag_name":"v3.0.1","prerelease":true},
			{"tag_name":"nightly"}]`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func names(list []updates.Release) (out string) {
	for _, r := range list {
		out += r.Version + " "
	}
	return out
}

func TestReleases_NewestFirstWithoutDraftsAndSayingNothingOfTheInstance(t *testing.T) {
	status, seen := 200, http.Header{}
	src := updates.Source{URL: github(t, &status, &seen).URL + "/"}
	list, err := src.Releases(context.Background())
	if err != nil || names(list) != "2.0.0 1.10.0 1.2.0 1.0.0 " || list[1].Notes != "dez" {
		t.Fatalf("%q %v", names(list), err)
	}
	if seen.Get("User-Agent") != "Codice" || seen.Get("Authorization") != "" || seen.Get("Referer") != "" {
		t.Errorf("the request said too much: %v", seen)
	}
	if got := names(updates.After(list, "1.2.0")); got != "2.0.0 1.10.0 " {
		t.Errorf("after 1.2.0: %q", got)
	}
	if got := names(updates.After(list, "abc1234")); got != "2.0.0 1.10.0 1.2.0 1.0.0 " {
		t.Errorf("for a copy built from the source: %q", got)
	}
}

func TestExchange_ARequestIsTakenOnce(t *testing.T) {
	x := updates.Exchange{Dir: t.TempDir()}
	now := time.Now()
	if x.Ready(now) || x.Pending() || x.Status() != nil || (updates.Exchange{}).Ready(now) {
		t.Fatal("an empty folder is not an updater")
	}
	if err := x.SignOfLife(now); err != nil || !x.Ready(now) || x.Ready(now.Add(2*time.Minute)) {
		t.Fatal("the sign of life should last a minute", err)
	}
	if err := x.Ask(updates.Request{ID: "a", Version: "1.1.0"}); err != nil || !x.Pending() {
		t.Fatal(err)
	}
	if r, err := x.Take(); err != nil || r == nil || r.Version != "1.1.0" {
		t.Fatal(r, err)
	}
	if r, err := x.Take(); r != nil || err != nil || x.Pending() {
		t.Fatal("taken twice", r, err)
	}
	os.WriteFile(filepath.Join(x.Dir, "request.json"), []byte("{"), 0o600)
	if r, err := x.Take(); r != nil || err == nil {
		t.Fatal("half a file was accepted")
	}
	if _, err := os.Stat(filepath.Join(x.Dir, "request.json")); !os.IsNotExist(err) {
		t.Error("a request that cannot be read would be tried forever")
	}
}

type env struct {
	db     *sql.DB
	s      *updates.Service
	now    time.Time
	status int
	owner  string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	db := testdb.Open(t)
	if err := database.Migrate(db); err != nil {
		t.Fatal(err)
	}
	e := &env{db: db, now: time.Date(2027, 1, 5, 12, 0, 0, 0, time.UTC), status: 200}
	if err := db.QueryRow(`INSERT INTO users (username, email, password_hash, role) VALUES ('dono', 'd@x', 'x', 'owner') RETURNING id`).Scan(&e.owner); err != nil {
		t.Fatal(err)
	}
	e.s = &updates.Service{DB: db, Current: "1.0.0", Source: updates.Source{URL: github(t, &e.status, nil).URL},
		Exchange: updates.Exchange{Dir: t.TempDir()}, Now: func() time.Time { return e.now }}
	return e
}

func (e *env) scalar(t *testing.T, q string, args ...any) string {
	t.Helper()
	var s sql.NullString
	if err := e.db.QueryRow(q, args...).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s.String
}

func TestService_AsksOnceADayUnlessTurnedOff(t *testing.T) {
	e, ctx := newEnv(t), context.Background()
	if set, err := e.s.Settings(ctx); err != nil || !set.Check || set.Auto {
		t.Fatalf("by default it looks and does not install: %+v %v", set, err)
	}
	if err := e.s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	f, _ := e.s.Found(ctx)
	if names(f.Releases) != "2.0.0 1.10.0 1.2.0 " || !f.At.Equal(e.now) {
		t.Fatalf("%+v", f)
	}
	first := e.now
	e.now = e.now.Add(23 * time.Hour)
	e.s.Tick(ctx)
	if f, _ = e.s.Found(ctx); !f.TriedAt.Equal(first) {
		t.Error("asked again before a day went by")
	}
	// A day without an answer keeps what was known.
	e.now, e.status = e.now.Add(2*time.Hour), 503
	e.s.Tick(ctx)
	if f, _ = e.s.Found(ctx); f.Error == "" || len(f.Releases) != 3 || !f.At.Equal(first) || !f.TriedAt.Equal(e.now) {
		t.Errorf("after a failure: %+v", f)
	}
	if err := e.s.SetSettings(ctx, updates.Settings{Check: false, Hour: 4, Timezone: "UTC"}, e.owner); err != nil {
		t.Fatal(err)
	}
	last := e.now
	e.now = e.now.Add(100 * time.Hour)
	e.s.Tick(ctx)
	if f, _ = e.s.Found(ctx); !f.TriedAt.Equal(last) {
		t.Error("asked after being turned off")
	}
	if e.scalar(t, `SELECT count(*) FROM audit_log WHERE action = 'update.settings'`) != "1" {
		t.Error("the choice is not in the audit")
	}
}

func TestService_RequestOnlyAKnownNewerVersionWithTheUpdaterThere(t *testing.T) {
	e, ctx := newEnv(t), context.Background()
	e.s.Check(ctx)
	if err := e.s.Request(ctx, "1.2.0", e.owner); !errors.Is(err, updates.ErrNotReady) {
		t.Errorf("without the updater: %v", err)
	}
	e.s.Exchange.SignOfLife(e.now)
	for _, v := range []string{"1.0.0", "0.9.0", "9.0.0", "", "../x"} {
		if err := e.s.Request(ctx, v, e.owner); !errors.Is(err, updates.ErrUnknown) {
			t.Errorf("%q: %v", v, err)
		}
	}
	if err := e.s.Request(ctx, "1.2.0", e.owner); err != nil {
		t.Fatal(err)
	}
	if err := e.s.Request(ctx, "1.10.0", e.owner); !errors.Is(err, updates.ErrBusy) {
		t.Errorf("two at once: %v", err)
	}
	if r, _ := e.s.Exchange.Take(); r == nil || r.Version != "1.2.0" || r.ID == "" {
		t.Errorf("%+v", r)
	}
	e.s.Exchange.SetStatus(updates.Status{ID: "a", State: updates.Running})
	if err := e.s.Request(ctx, "1.10.0", e.owner); !errors.Is(err, updates.ErrBusy) {
		t.Errorf("while one runs: %v", err)
	}
	e.s.Current = "abc1234"
	if err := e.s.Request(ctx, "1.2.0", e.owner); !errors.Is(err, updates.ErrNotNumbered) {
		t.Errorf("built from the source: %v", err)
	}
	if e.scalar(t, `SELECT count(*) FROM audit_log WHERE action = 'update.requested'`) != "1" {
		t.Error("the request is not in the audit, or a refused one is")
	}
}

func TestService_AutomaticWaitsForTheHourAndStaysInTheSameMajor(t *testing.T) {
	e, ctx := newEnv(t), context.Background()
	turn := func() string {
		e.s.Exchange.SignOfLife(e.now)
		if err := e.s.Tick(ctx); err != nil {
			t.Fatal(err)
		}
		if r, _ := e.s.Exchange.Take(); r != nil {
			return r.Version
		}
		return ""
	}
	night := time.Date(2027, 1, 6, 7, 10, 0, 0, time.UTC) // 04:10 in São Paulo
	e.now = night
	if got := turn(); got != "" {
		t.Fatalf("installed %s without being asked to", got)
	}
	e.s.SetSettings(ctx, updates.Settings{Check: true, Auto: true, Hour: 4, Timezone: "America/Sao_Paulo"}, e.owner)
	e.now = night.Add(-3 * time.Hour) // 04:10 UTC, which is not the hour of the owner
	if got := turn(); got != "" {
		t.Errorf("installed %s at the wrong hour", got)
	}
	e.now = night
	if got := turn(); got != "1.10.0" {
		t.Errorf("chose %q, want the newest of the same major", got)
	}
	e.s.Exchange.SetStatus(updates.Status{ID: "a", State: updates.RolledBack, From: "1.0.0", To: "1.10.0"})
	if got := turn(); got != "" {
		t.Errorf("tried %s again after it did not stay", got)
	}
}

func TestService_TheOwnerIsToldOnceHowItEnded(t *testing.T) {
	e, ctx := newEnv(t), context.Background()
	count := func() string { return e.scalar(t, `SELECT string_agg(kind, ',') FROM security_notices`) }
	e.s.Exchange.SetStatus(updates.Status{ID: "a", State: updates.Running, From: "1.0.0", To: "1.2.0"})
	e.s.RecordOutcome(ctx)
	if count() != "" {
		t.Error("told before it ended")
	}
	e.s.Exchange.SetStatus(updates.Status{ID: "a", State: updates.RolledBack, From: "1.0.0", To: "1.2.0"})
	for i := 0; i < 2; i++ {
		if err := e.s.RecordOutcome(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if got := count(); got != "update_rolled_back" {
		t.Errorf("notices: %q", got)
	}
	// The next one takes its place, and leaves alone what is not about updates.
	e.db.Exec(`INSERT INTO security_notices (user_id, kind) VALUES ($1, 'owner_recovery_reset')`, e.owner)
	defer func() {
		e.s.Exchange.SetStatus(updates.Status{ID: "b", State: updates.Succeeded, From: "1.0.0", To: "1.2.1"})
		if err := e.s.RecordOutcome(ctx); err != nil {
			t.Error(err)
		}
		if got := e.scalar(t, `SELECT string_agg(kind, ',' ORDER BY kind) FROM security_notices WHERE acknowledged_at IS NULL`); got != "owner_recovery_reset,update_succeeded" {
			t.Errorf("open notices: %q", got)
		}
	}()
	if got := e.scalar(t, `SELECT string_agg(action || ' ' || (details->>'to'), ',') FROM audit_log`); got != "update.rolled_back 1.2.0" {
		t.Errorf("audit: %q", got)
	}
}

func TestSettings_Valid(t *testing.T) {
	good := updates.Settings{Hour: 23, Timezone: "America/Sao_Paulo"}
	if !good.Valid() {
		t.Error("a good one was refused")
	}
	for _, bad := range []updates.Settings{{Hour: 24, Timezone: "UTC"}, {Hour: -1, Timezone: "UTC"}, {Hour: 4}, {Hour: 4, Timezone: "Local"}, {Hour: 4, Timezone: "../etc/passwd"}} {
		if bad.Valid() {
			t.Errorf("%+v was accepted", bad)
		}
	}
}
