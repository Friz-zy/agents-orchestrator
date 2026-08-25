// UI/list parity endpoints (Phase 21): the surfaces any TUI/web client needs
// beyond single-resource reads — lists, pending approvals and a live log
// stream. All read paths reuse application/store logic; no new policy lives
// here.
package httpapi

import (
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/rzv/agents-orchestrator/internal/domain"
)

func limitParam(r *http.Request, def int) int {
	raw := r.URL.Query().Get("limit")
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 || n > 500 {
		return def
	}
	return n
}

// handleListProjects serves GET /api/v1/projects.
func (s *Server) handleListProjects(w http.ResponseWriter, r *http.Request) {
	projects, err := s.p1.Store.ListProjects(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list projects failed")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": projects})
}

// handleListTasks serves GET /api/v1/tasks?project=&limit=.
func (s *Server) handleListTasks(w http.ResponseWriter, r *http.Request) {
	tasks, err := s.p1.Store.ListTasks(r.Context(),
		domain.ID(r.URL.Query().Get("project")), limitParam(r, 100))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list tasks failed")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": tasks})
}

// handleListSessions serves GET /api/v1/sessions?project=&limit=.
func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	sessions, err := s.p1.Store.ListRecentSessions(r.Context(),
		domain.ID(r.URL.Query().Get("project")), limitParam(r, 100))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list sessions failed")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": sessions})
}

// handleListPendingApprovals serves GET /api/v1/approvals?limit=.
func (s *Server) handleListPendingApprovals(w http.ResponseWriter, r *http.Request) {
	approvals, err := s.p1.Store.ListPendingApprovals(r.Context(), limitParam(r, 50))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list approvals failed")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": approvals})
}

// handleSessionLogStream serves GET /api/v1/sessions/{id}/logs/stream as
// Server-Sent Events: each new redacted log entry is one `data:` frame with
// {stream, offset, data}; the stream ends when the session reaches a terminal
// state (event: end) or after a bounded window so clients reconnect cleanly.
func (s *Server) handleSessionLogStream(w http.ResponseWriter, r *http.Request) {
	sessionID := domain.ID(r.PathValue("id"))
	readLogs := s.p1.ReadLogs

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)

	send := func(event string, payload any) bool {
		data, err := json.Marshal(payload)
		if err != nil {
			return false
		}
		if event != "" {
			if _, err := w.Write([]byte("event: " + event + "\n")); err != nil {
				return false
			}
		}
		if _, err := w.Write([]byte("data: " + string(data) + "\n\n")); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}

	after := int64(-1) // log offsets are 0-based; ReadLogs returns offset > after
	ticker := time.NewTicker(400 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.After(10 * time.Minute)
	for {
		select {
		case <-r.Context().Done():
			return
		case <-deadline:
			return
		case <-ticker.C:
		}
		entries, err := readLogs.Execute(r.Context(), sessionID, after)
		if err != nil {
			return
		}
		for _, e := range entries {
			if e.Offset > after {
				after = e.Offset
			}
			if !send("", map[string]any{"stream": e.Stream, "offset": e.Offset,
				"data": e.Data}) {
				return
			}
		}
		session, gerr := s.p1.Store.GetSession(r.Context(), sessionID)
		if gerr != nil {
			return
		}
		if domain.IsSessionTerminal(session.Status) && len(entries) == 0 {
			_ = send("end", map[string]string{"status": string(session.Status)})
			return
		}
	}
}
