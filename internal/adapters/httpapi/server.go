// Package httpapi implements the Phase-4 thin HTTP adapter over application
// services (plan 005 §5 Phase 4). CLI and HTTP exercise identical use cases.
// The server binds loopback by default and emits structured operational logs
// that exclude prompts, secrets, and raw command environment.
package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/rzv/agents-orchestrator/internal/bootstrap"
)

// Server is the thin HTTP adapter over the Phase-1 application use cases.
type Server struct {
	p1     *bootstrap.Phase1
	logger *slog.Logger
	mux    *http.ServeMux
	addr   string
	tokens *attachTokenStore
}

// New creates the HTTP server. The caller owns the Phase1 container (and its
// store); the server never opens or closes the store.
func New(p1 *bootstrap.Phase1, addr string, logger *slog.Logger) *Server {
	if logger == nil {
		logger = slog.New(slog.NewJSONHandler(discardWriter{}, &slog.HandlerOptions{Level: slog.LevelInfo}))
	}
	s := &Server{
		p1:     p1,
		logger: logger,
		mux:    http.NewServeMux(),
		addr:   addr,
		tokens: newAttachTokenStore(),
	}
	s.register()
	return s
}

// Handler returns the composed HTTP handler with middleware applied.
func (s *Server) Handler() http.Handler {
	return s.recoverMiddleware(s.loggingMiddleware(s.mux))
}

// ListenAndServe starts the HTTP server. It blocks until the context is
// cancelled or the listener fails.
func (s *Server) ListenAndServe(ctx context.Context) error {
	srv := &http.Server{
		Addr:              s.addr,
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		s.logger.Info("http server starting", "addr", s.addr)
		errCh <- srv.ListenAndServe()
	}()
	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	case err := <-errCh:
		return err
	}
}

func (s *Server) register() {
	// Health
	s.mux.HandleFunc("GET /api/v1/health", s.handleHealth)
	s.mux.HandleFunc("GET /api/v1/readiness", s.handleReadiness)

	// Projects
	s.mux.HandleFunc("POST /api/v1/projects", s.handleCreateProject)
	s.mux.HandleFunc("GET /api/v1/projects", s.handleListProjects)
	s.mux.HandleFunc("GET /api/v1/tasks", s.handleListTasks)
	s.mux.HandleFunc("GET /api/v1/sessions", s.handleListSessions)
	s.mux.HandleFunc("GET /api/v1/approvals", s.handleListPendingApprovals)
	s.mux.HandleFunc("GET /api/v1/sessions/{id}/logs/stream", s.handleSessionLogStream)

	// Tasks
	s.mux.HandleFunc("POST /api/v1/tasks", s.handleCreateTask)
	s.mux.HandleFunc("GET /api/v1/tasks/{id}", s.handleGetTask)
	s.mux.HandleFunc("POST /api/v1/tasks/{id}/transitions", s.handleTransitionTask)

	// Sessions
	s.mux.HandleFunc("POST /api/v1/run", s.handleRun)
	// OpenAI-compatible client surface (Phase 5.2)
	s.mux.HandleFunc("GET /v1/models", s.handleProxyModels)
	s.mux.HandleFunc("GET /v1/usage", s.handleProxyUsage)
	s.mux.HandleFunc("GET /v1/mcp/{server}/tools", s.handleProxyMCPTools)
	s.mux.HandleFunc("POST /v1/mcp/{server}/tools/call", s.handleProxyMCPCall)
	if s.p1 != nil && s.p1.ProxyMetrics != nil {
		s.mux.HandleFunc("GET /metrics", s.handlePrometheusMetrics)
	}
	s.mux.HandleFunc("GET /api/v1/proxy/admin/usage", s.handleProxyAdminUsage)
	s.mux.HandleFunc("GET /api/v1/proxy/admin/providers", s.handleProxyAdminProviders)
	s.mux.HandleFunc("GET /api/v1/proxy/admin/providers/{name}/models", s.handleProxyAdminModels)
	s.mux.HandleFunc("POST /v1/chat/completions", s.handleProxyChatCompletions)

	s.mux.HandleFunc("POST /api/v1/sessions", s.handleStartSession)
	s.mux.HandleFunc("GET /api/v1/sessions/{id}", s.handleGetSession)
	s.mux.HandleFunc("POST /api/v1/sessions/{id}/cancel", s.handleCancelSession)
	s.mux.HandleFunc("POST /api/v1/sessions/{id}/retry", s.handleRetrySession)
	s.mux.HandleFunc("GET /api/v1/sessions/{id}/logs", s.handleSessionLogs)

	// Approvals
	s.mux.HandleFunc("GET /api/v1/approvals/{id}", s.handleGetApproval)
	s.mux.HandleFunc("POST /api/v1/approvals/{id}/decision", s.handleDecideApproval)

	// Artifacts
	s.mux.HandleFunc("GET /api/v1/sessions/{id}/artifacts", s.handleListArtifacts)

	// Audit
	s.mux.HandleFunc("GET /api/v1/audit-events", s.handleListAudit)

	// Metrics
	s.mux.HandleFunc("GET /api/v1/metrics", s.handleMetrics)
}
