package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"

	"github.com/rzv/agents-orchestrator/internal/adapters/httpapi"
	"github.com/rzv/agents-orchestrator/internal/bootstrap"
)

// runServe starts the HTTP adapter. The global --data-dir extracted by main
// is forwarded here; an explicit local --data-dir flag wins when both are
// given. Without either, bootstrap resolves ORCHESTRATOR_DATA_DIR, then
// ~/.agents.
func runServe(args []string, globalDataDir string) {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	addr := fs.String("addr", "127.0.0.1:9191", "listen address (loopback by default)")
	dataDir := fs.String("data-dir", "", "data directory override")
	_ = fs.Parse(args)
	resolvedDataDir := *dataDir
	if resolvedDataDir == "" {
		resolvedDataDir = globalDataDir
	}
	container, err := bootstrap.New(bootstrap.Options{DataDir: resolvedDataDir})
	if err != nil {
		fatal("bootstrap: %v", err)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	p1, err := container.Open(ctx)
	if err != nil {
		fatal("open store: %v", err)
	}
	defer p1.Store.Close()
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	// Verify the bind is loopback unless explicitly overridden.
	if !isLoopback(*addr) {
		logger.Warn("server binding to non-loopback address; ensure network authorization exists", "addr", *addr)
	}
	srv := httpapi.New(p1, *addr, logger)
	fmt.Fprintf(os.Stdout, "agents serve listening on %s\n", *addr)
	if err := srv.ListenAndServe(ctx); err != nil {
		logger.Error("server stopped", "error", err)
	}
}

func isLoopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
