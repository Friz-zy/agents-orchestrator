// Command agents-tui is the Bubble Tea operator dashboard over the local
// data directory (Phase 23): sessions/tasks/approvals with log tail,
// approval decisions and session cancel.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/rzv/agents-orchestrator/internal/adapters/tui"
	"github.com/rzv/agents-orchestrator/internal/bootstrap"
)

func main() {
	dataDir := flag.String("data-dir", "", "data directory override")
	flag.Parse()
	container, err := bootstrap.New(bootstrap.Options{DataDir: *dataDir})
	if err != nil {
		fmt.Fprintln(os.Stderr, "bootstrap:", err)
		os.Exit(1)
	}
	p1, err := container.Open(context.Background())
	if err != nil {
		fmt.Fprintln(os.Stderr, "open store:", err)
		os.Exit(1)
	}
	defer p1.Store.Close()

	if _, err := tea.NewProgram(tui.New(p1), tea.WithAltScreen()).Run(); err != nil {
		fmt.Fprintln(os.Stderr, "tui:", err)
		os.Exit(1)
	}
}
