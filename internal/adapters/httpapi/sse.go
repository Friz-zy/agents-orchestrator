package httpapi

import (
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/rzv/agents-orchestrator/internal/domain"
)

// handleSessionLogs streams durable redacted log entries. Without the
// Accept: text/event-stream header it returns a single JSON snapshot; with SSE
// it polls for new entries and streams them with a resume cursor.
func (s *Server) handleSessionLogs(w http.ResponseWriter, r *http.Request) {
	sessionID := domain.ID(r.PathValue("id"))
	afterStr := r.URL.Query().Get("after")
	var after int64
	if afterStr != "" {
		v, err := strconv.ParseInt(afterStr, 10, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid after offset")
			return
		}
		after = v
	}
	if r.Header.Get("Accept") == "text/event-stream" {
		s.streamLogsSSE(w, r, sessionID, after)
		return
	}
	entries, err := s.p1.ReadLogs.Execute(r.Context(), sessionID, after)
	if err != nil {
		writeError(w, http.StatusNotFound, "session logs unavailable")
		return
	}
	type logEntryDTO struct {
		Offset int64  `json:"offset"`
		Stream string `json:"stream"`
		Data   string `json:"data"`
	}
	dtos := make([]logEntryDTO, len(entries))
	var maxOffset int64
	for i, e := range entries {
		dtos[i] = logEntryDTO{Offset: e.Offset, Stream: e.Stream, Data: e.Data}
		if e.Offset > maxOffset {
			maxOffset = e.Offset
		}
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"entries": dtos, "resume_after": maxOffset})
}

func (s *Server) streamLogsSSE(w http.ResponseWriter, r *http.Request, sessionID domain.ID, after int64) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()
	cursor := after
	ctx := r.Context()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			entries, err := s.p1.ReadLogs.Execute(ctx, sessionID, cursor)
			if err != nil {
				fmt.Fprintf(w, "event: error\ndata: {\"error\":\"logs unavailable\"}\n\n")
				flusher.Flush()
				return
			}
			for _, e := range entries {
				fmt.Fprintf(w, "data: {\"offset\":%d,\"stream\":%q,\"data\":%q}\n\n", e.Offset, e.Stream, e.Data)
				if e.Offset > cursor {
					cursor = e.Offset
				}
			}
			flusher.Flush()
		}
	}
}
