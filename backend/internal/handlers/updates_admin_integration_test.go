package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/ocnaibill/codice/backend/internal/middleware"
	"github.com/ocnaibill/codice/backend/internal/updates"
)

func TestUpdatesAdmin_FromTheNewsToTheRequest(t *testing.T) {
	db := migratedDB(t)
	hash, _ := bcrypt.GenerateFromPassword([]byte("s3cret"), 4)
	var owner string
	if err := db.QueryRow(`INSERT INTO users (username, email, password_hash, role) VALUES ('dono', 'd@x', $1, 'owner') RETURNING id`, string(hash)).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[{"tag_name":"v1.1.0","body":"### Novo"},{"tag_name":"v1.0.0"}]`))
	}))
	defer github.Close()
	h := &UpdatesHandler{Updates: &updates.Service{DB: db, Current: "1.0.0", Source: updates.Source{URL: github.URL}, Exchange: updates.Exchange{Dir: t.TempDir()}}}
	as := func(role string, f http.HandlerFunc, body string) (int, map[string]any, string) {
		req := httptest.NewRequest("POST", "/", strings.NewReader(body))
		ctx := context.WithValue(req.Context(), middleware.UserRoleKey, role)
		rec := httptest.NewRecorder()
		f(rec, req.WithContext(context.WithValue(ctx, middleware.UserIDKey, owner)))
		var out map[string]any
		json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out, rec.Body.String()
	}

	code, v, _ := as("owner", h.Get, "")
	if code != 200 || v["numbered"] != true || v["ready"] != false || v["checkedAt"] != nil || len(v["releases"].([]any)) != 0 {
		t.Fatalf("%d %v", code, v)
	}
	if _, v, _ = as("owner", h.Check, ""); len(v["releases"].([]any)) != 1 || v["checkedAt"] == nil {
		t.Fatalf("after looking: %v", v)
	}
	for body, want := range map[string]int{
		`{"version":"1.1.0","password":"wrong"}`: 403, `{"version":"1.1.0"}`: 400, `{"version":"1.1.0","password":"s3cret"}`: 409, // no updater yet
	} {
		if code, _, text := as("owner", h.Run, body); code != want || h.Updates.Exchange.Pending() {
			t.Errorf("%s: %d %s, want %d", body, code, text, want)
		}
	}
	h.Updates.Exchange.SignOfLife(time.Now())
	if code, _, text := as("owner", h.Run, `{"version":"1.1.0","password":"s3cret"}`); code != 202 || !h.Updates.Exchange.Pending() {
		t.Fatalf("%d %s", code, text)
	}
	if code, _, _ := as("owner", h.Run, `{"version":"1.1.0","password":"s3cret"}`); code != 409 {
		t.Errorf("twice: %d, want 409", code)
	}

	// What Docker said, and where the package is, are for the owner alone.
	h.Updates.Exchange.SetStatus(updates.Status{ID: "a", State: updates.RolledBack, Code: "start", Detail: "boom", Backup: "/backups/a.tar"})
	if _, _, text := as("admin", h.Get, ""); strings.Contains(text, "boom") || strings.Contains(text, "/backups") || !strings.Contains(text, "rolled_back") {
		t.Errorf("an admin reads: %s", text)
	}
	if _, _, text := as("owner", h.Get, ""); !strings.Contains(text, "boom") || !strings.Contains(text, "/backups/a.tar") {
		t.Errorf("the owner reads: %s", text)
	}

	if code, _, _ := as("owner", h.Configure, `{"check":true,"auto":true,"hour":25,"timezone":"UTC"}`); code != 400 {
		t.Errorf("hour 25: %d", code)
	}
	if code, v, _ := as("owner", h.Configure, `{"check":true,"auto":true,"hour":3,"timezone":"America/Sao_Paulo"}`); code != 200 || v["settings"].(map[string]any)["hour"] != float64(3) {
		t.Errorf("%d %v", code, v)
	}
}
