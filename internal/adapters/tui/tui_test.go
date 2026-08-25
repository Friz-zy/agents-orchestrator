package tui

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rzv/agents-orchestrator/internal/bootstrap"
)

// TestModelRendersWithoutCrash drives Update/View against a real bootstrap
// container (no TTY): refresh populates lists and the view renders headers.
func TestModelRendersWithoutCrash(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	container, err := bootstrap.New(bootstrap.Options{DataDir: dataDir})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := container.Init.Execute(context.Background()); err != nil {
		t.Fatal(err)
	}
	p1, err := container.Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer p1.Store.Close()

	m := New(p1)
	m2, cmd := m.Update(nil) // nil msg is ignored but must not panic
	if m2 == nil {
		t.Fatal("nil model after update")
	}
	_ = cmd
	view := m2.(interface{ View() string }).View()
	for _, want := range []string{"sessions", "tasks", "approvals", "q quit"} {
		if !strings.Contains(view, want) {
			t.Fatalf("view missing %q:\n%s", want, view)
		}
	}
}
