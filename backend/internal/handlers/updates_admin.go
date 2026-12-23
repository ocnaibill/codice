package handlers

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/ocnaibill/codice/backend/internal/middleware"
	"github.com/ocnaibill/codice/backend/internal/updates"
)

// UpdatesHandler is the "Atualizações" part of the "Sistema" tab (DEC-204): which versions came out after this one, what they bring, and
// how an update is going. The owner starts one; the updater, another service, is who does it.
type UpdatesHandler struct{ Updates *updates.Service }

func (h *UpdatesHandler) view(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	set, err := h.Updates.Settings(ctx)
	if err != nil {
		http.Error(w, "Error reading the updates", http.StatusInternalServerError)
		return
	}
	found, err := h.Updates.Found(ctx)
	if err != nil {
		http.Error(w, "Error reading the updates", http.StatusInternalServerError)
		return
	}
	_, numbered := updates.Parse(h.Updates.Current)
	st := h.Updates.Exchange.Status()
	if role, _ := ctx.Value(middleware.UserRoleKey).(string); role != "owner" && st != nil {
		// What Docker said and where the package is are the owner's, as in the backups.
		st.Detail, st.Backup = "", ""
	}
	out := map[string]any{
		"current": h.Updates.Current, "numbered": numbered, "settings": set,
		// The database may still hold the answer from before this version: only what comes after it is news.
		"releases":  updates.After(found.Releases, h.Updates.Current),
		"checkedAt": nil, "checkFailed": found.Error != "",
		"ready": h.Updates.Exchange.Ready(h.Updates.Clock()), "pending": h.Updates.Exchange.Pending(), "status": st,
	}
	if !found.At.IsZero() {
		out["checkedAt"] = found.At
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(out)
}

// Get answers GET /admin/updates (staff).
func (h *UpdatesHandler) Get(w http.ResponseWriter, r *http.Request) { h.view(w, r) }

// Check answers POST /admin/updates/check (owner): asks for new versions now.
func (h *UpdatesHandler) Check(w http.ResponseWriter, r *http.Request) {
	if _, err := h.Updates.Check(r.Context()); err != nil {
		http.Error(w, "Error reading the updates", http.StatusInternalServerError)
		return
	}
	h.view(w, r)
}

// Configure answers PUT /admin/updates/settings (owner).
func (h *UpdatesHandler) Configure(w http.ResponseWriter, r *http.Request) {
	var set updates.Settings
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&set); err != nil {
		http.Error(w, "Invalid JSON payload", http.StatusBadRequest)
		return
	}
	if !set.Valid() {
		http.Error(w, "Escolha uma hora de 0 a 23 e um fuso horário conhecido.", http.StatusBadRequest)
		return
	}
	if err := h.Updates.SetSettings(r.Context(), set, currentUserID(r)); err != nil {
		http.Error(w, "Error saving the updates", http.StatusInternalServerError)
		return
	}
	h.view(w, r)
}

// Run answers POST /admin/updates/run (owner). The password is asked again: a session alone must not be enough to replace the server.
func (h *UpdatesHandler) Run(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Version  string `json:"version"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil || req.Password == "" {
		http.Error(w, "The password is required", http.StatusBadRequest)
		return
	}
	ok, err := ownPasswordMatches(r.Context(), h.Updates.DB, currentUserID(r), req.Password)
	if err != nil {
		http.Error(w, "Error checking the password", http.StatusInternalServerError)
		return
	}
	if !ok {
		http.Error(w, "The password is not correct", http.StatusForbidden)
		return
	}
	switch err := h.Updates.Request(r.Context(), req.Version, currentUserID(r)); {
	case errors.Is(err, updates.ErrNotNumbered):
		http.Error(w, "Esta cópia foi construída do código-fonte: atualize pelo servidor.", http.StatusConflict)
	case errors.Is(err, updates.ErrNotReady):
		http.Error(w, "O serviço de atualização não está rodando.", http.StatusConflict)
	case errors.Is(err, updates.ErrBusy):
		http.Error(w, "Já há uma atualização em andamento.", http.StatusConflict)
	case errors.Is(err, updates.ErrUnknown):
		http.Error(w, "Essa versão não está entre as novas. Procure de novo.", http.StatusConflict)
	case err != nil:
		http.Error(w, "Error asking for the update", http.StatusInternalServerError)
	default:
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		json.NewEncoder(w).Encode(map[string]any{"version": req.Version})
	}
}
