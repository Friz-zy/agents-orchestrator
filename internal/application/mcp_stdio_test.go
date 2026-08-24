package application_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rzv/agents-orchestrator/internal/adapters/idgen"
	"github.com/rzv/agents-orchestrator/internal/adapters/sqlite"
	"github.com/rzv/agents-orchestrator/internal/application"
)

// TestMCPStdioTransportWithFakeServer drives the stdio transport against a
// fake MCP server implemented as a python3 script: initialize handshake ->
// tools/list -> tools/call, proving the argv-only spawn path end to end.
func TestMCPStdioTransportWithFakeServer(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not installed")
	}
	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })

	const fakeServer = `import json, sys
def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()
initialized = False
for line in sys.stdin:
    if not line.strip():
        continue
    req = json.loads(line)
    method = req.get("method", "")
    if method == "initialize":
        send({"jsonrpc": "2.0", "id": req["id"], "result": {"protocolVersion": "2024-11-05",
              "capabilities": {}, "serverInfo": {"name": "fake", "version": "0"}}})
        send({"jsonrpc": "2.0", "method": "notifications/initialized"})
        initialized = True
        continue
    if not initialized:
        continue
    if method == "tools/list":
        send({"jsonrpc": "2.0", "id": req["id"], "result": {"tools": [
            {"name": "echo", "description": "echo"}]}})
    elif method == "tools/call":
        send({"jsonrpc": "2.0", "id": req["id"], "result": {"content": [
            {"type": "text", "text": "stdio-ok"}]}})`

	scriptPath := filepath.Join(t.TempDir(), "fake_mcp.py")
	if err := writeScript(scriptPath, "#!/usr/bin/env python3\n"+fakeServer+"\n"); err != nil {
		t.Fatal(err)
	}

	registry := application.NewMCPServerRegistry(store, idgen.NewGenerator(), idgen.NewClock())
	err = registry.SeedFromConfig(ctx, []application.ConfiguredMCPServer{{
		Name:         "pyfs",
		Transport:    "stdio",
		Command:      []string{"python3", scriptPath},
		AllowedTools: []string{"echo"},
		Enabled:      true,
	}})
	if err != nil {
		t.Fatal(err)
	}

	listRaw, err := registry.Dispatch(ctx, "pyfs", "tools/list", "", nil)
	if err != nil {
		t.Fatalf("stdio tools/list: %v", err)
	}
	if !strings.Contains(string(listRaw), `"echo"`) {
		t.Fatalf("stdio tools/list missing echo: %s", listRaw)
	}
	callRaw, err := registry.Dispatch(ctx, "pyfs", "tools/call", "echo",
		map[string]any{"x": 1})
	if err != nil {
		t.Fatalf("stdio tools/call: %v", err)
	}
	if !strings.Contains(string(callRaw), "stdio-ok") {
		t.Fatalf("stdio call result wrong: %s", callRaw)
	}
}

func writeScript(path, content string) error {
	return os.WriteFile(path, []byte(content), 0o755)
}
