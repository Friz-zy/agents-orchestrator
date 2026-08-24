package application_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rzv/agents-orchestrator/internal/adapters/idgen"
	"github.com/rzv/agents-orchestrator/internal/adapters/sqlite"
	"github.com/rzv/agents-orchestrator/internal/application"
)

// fakeMCPServer is a stateless JSON-RPC endpoint implementing tools/list and
// tools/call with one echo tool.
func fakeMCPServer(t *testing.T, secret string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer "+secret {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var req struct {
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		var result any
		switch req.Method {
		case "tools/list":
			result = map[string]any{"tools": []map[string]string{
				{"name": "echo", "description": "echoes input"},
				{"name": "hidden", "description": "not allowlisted"},
			}}
		case "tools/call":
			var params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			}
			_ = json.Unmarshal(req.Params, &params)
			blob, _ := json.Marshal(params.Arguments)
			result = map[string]any{"content": []map[string]string{
				{"type": "text", "text": string(blob)},
			}}
		default:
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0", "id": 1, "result": result,
		})
	}))
}

func TestMCPRegistrySeedStatusAuditAndDispatch(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	upstream := fakeMCPServer(t, "mcp-e2e-secret")
	defer upstream.Close()

	registry := application.NewMCPServerRegistry(store, idgen.NewGenerator(), idgen.NewClock())
	err = registry.SeedFromConfig(ctx, []application.ConfiguredMCPServer{{
		Name: "toolsrv", Transport: "http", URL: upstream.URL,
		Credential:   []byte("mcp-e2e-secret"),
		ProjectScope: "project:p",
		AllowedTools: []string{"echo"}, // hidden is NOT allowlisted
		Enabled:      true,
	}})
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	if err := registry.SeedFromConfig(ctx, []application.ConfiguredMCPServer{{
		Name: "toolsrv", Transport: "http",
	}}); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatal("duplicate server accepted")
	}

	statuses := registry.Status()
	if len(statuses) != 1 || statuses[0].ToolsAllowList != 1 || !statuses[0].Enabled {
		t.Fatalf("status wrong: %+v", statuses)
	}
	if registry.ToolAllowed("toolsrv", "hidden") {
		t.Fatal("non-allowlisted tool reported allowed")
	}

	raw, err := registry.Dispatch(ctx, "toolsrv", "tools/list", "", nil)
	if err != nil {
		t.Fatalf("dispatch list: %v", err)
	}
	if strings.Contains(string(raw), `"hidden"`) {
		t.Fatal("allowlist did not filter declared capabilities")
	}
	if !strings.Contains(string(raw), `"echo"`) {
		t.Fatalf("tools/list missing allowlisted tool: %s", raw)
	}

	called, err := registry.Dispatch(ctx, "toolsrv", "tools/call", "echo",
		map[string]any{"text": "hi"})
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	if !strings.Contains(string(called), "hi") {
		t.Fatalf("tool result wrong: %s", called)
	}

	events, err := application.NewReadAudit(store).Execute(ctx, application.ReadAuditInput{})
	if err != nil {
		t.Fatal(err)
	}
	sawRegistered := false
	for _, e := range events {
		if e.Action == "proxy.mcp_server_registered" && strings.Contains(e.Detail, `"toolsrv"`) {
			sawRegistered = true
		}
	}
	if !sawRegistered {
		t.Fatal("mcp registration not audited")
	}
}
