package application

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/rzv/agents-orchestrator/internal/adapters/mcpgateway"
	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

// MCPServerRegistry is the Phase 5.5 static allowlist registry: servers come
// exclusively from validated config (no dynamic loading), are audited at
// seed time, and expose capability declarations filtered by the operator's
// allowed_tools list.
type MCPServerRegistry struct {
	store   ports.Store
	ids     ports.IDGenerator
	clock   ports.Clock
	servers map[string]MCPEntry
	order   []string
}

// MCPEntry couples the config spec with its transport client factory.
type MCPEntry struct {
	Name         string
	Transport    string // stdio | http
	Command      []string
	URL          string
	Credential   []byte // http only; resolved from vault at bootstrap
	ProjectScope string
	AllowedTools map[string]bool
	Enabled      bool
}

func NewMCPServerRegistry(store ports.Store, ids ports.IDGenerator, clock ports.Clock) *MCPServerRegistry {
	return &MCPServerRegistry{store: store, ids: ids, clock: clock,
		servers: map[string]MCPEntry{}}
}

// ConfiguredMCPServer is the bootstrap-facing declaration.
type ConfiguredMCPServer struct {
	Name         string
	Transport    string
	Command      []string
	URL          string
	Credential   []byte
	ProjectScope string
	AllowedTools []string
	Enabled      bool
}

// SeedFromConfig registers every declared server and audits the event.
func (r *MCPServerRegistry) SeedFromConfig(ctx context.Context, servers []ConfiguredMCPServer) error {
	for _, s := range servers {
		name := strings.TrimSpace(s.Name)
		if name == "" {
			return fmt.Errorf("mcp registry: server name must not be empty")
		}
		if _, dup := r.servers[name]; dup {
			return fmt.Errorf("mcp registry: duplicate server %q", name)
		}
		allowed := map[string]bool{}
		for _, tool := range s.AllowedTools {
			allowed[tool] = true
		}
		r.servers[name] = MCPEntry{
			Name: name, Transport: s.Transport, Command: append([]string(nil), s.Command...),
			URL: s.URL, Credential: append([]byte(nil), s.Credential...),
			ProjectScope: s.ProjectScope, AllowedTools: allowed, Enabled: s.Enabled,
		}
		r.order = append(r.order, name)
		raw, err := r.ids.New()
		if err != nil {
			return err
		}
		if err := r.store.Atomic(ctx, func(tx ports.Tx) error {
			_, err := tx.AppendAudit(ctx, domain.AuditEvent{
				ID:     domain.ID("audit_" + string(raw)),
				Actor:  "bootstrap",
				Action: "proxy.mcp_server_registered",
				Detail: fmt.Sprintf("server %q transport=%s tools_allowlisted=%d project_scope=%q enabled=%t",
					name, s.Transport, len(s.AllowedTools), s.ProjectScope, s.Enabled),
				CreatedAt: r.clock.Now(),
			})
			return err
		}); err != nil {
			return fmt.Errorf("mcp registry: audit %q: %w", name, err)
		}
	}
	return nil
}

// MCPStatus is one server's administrative view.
type MCPStatus struct {
	Name           string
	Transport      string
	Enabled        bool
	ProjectScope   string
	AllowedTools   []string
	ToolsAllowList int
}

// Status lists registered servers without touching upstreams.
func (r *MCPServerRegistry) Status() []MCPStatus {
	out := make([]MCPStatus, 0, len(r.order))
	for _, name := range r.order {
		e := r.servers[name]
		tools := make([]string, 0, len(e.AllowedTools))
		for t := range e.AllowedTools {
			tools = append(tools, t)
		}
		out = append(out, MCPStatus{Name: name, Transport: e.Transport,
			Enabled: e.Enabled, ProjectScope: e.ProjectScope,
			AllowedTools: tools, ToolsAllowList: len(e.AllowedTools)})
	}
	return out
}

// Get returns the entry for authorization and dispatch.
func (r *MCPServerRegistry) Get(name string) (MCPEntry, bool) {
	e, ok := r.servers[name]
	return e, ok
}

// Order returns seeded server names in registration order.
func (r *MCPServerRegistry) Order() []string { return append([]string(nil), r.order...) }

// ToolAllowed reports whether tool is within the server's explicit allowlist.
func (r *MCPServerRegistry) ToolAllowed(serverName, tool string) bool {
	e, ok := r.servers[serverName]
	if !ok {
		return false
	}
	return e.AllowedTools[tool]
}

// Enabled reports whether the server participates in serving.
func (r *MCPServerRegistry) Enabled(serverName string) bool {
	e, ok := r.servers[serverName]
	if !ok {
		return false
	}
	return e.Enabled
}

// ProjectScope returns the configured binding for a server.
func (r *MCPServerRegistry) ProjectScope(serverName string) string {
	return r.servers[serverName].ProjectScope
}

// Dispatch runs one tools/list or tools/call sequence over the right
// transport, spawning/closing stdio servers around the call.
func (r *MCPServerRegistry) Dispatch(ctx context.Context, serverName, method string,
	tool string, arguments map[string]any) (json.RawMessage, error) {

	e, ok := r.servers[serverName]
	if !ok {
		return nil, applicationMustTerminalErrorWithCorrelation(
			r.clock.Now().UnixNano(), domain.ProxyErrMCPServerUnknown,
			"unknown mcp server")
	}
	if !e.Enabled {
		return nil, applicationMustTerminalErrorWithCorrelation(
			r.clock.Now().UnixNano(), domain.ProxyErrMCPServerUnknown,
			"mcp server disabled")
	}
	switch e.Transport {
	case "http":
		client, err := mcpgateway.NewHTTPClient(e.URL, e.Credential)
		if err != nil {
			return nil, err
		}
		if method == "tools/list" {
			rawList, lerr := client.Call(ctx, "tools/list", map[string]any{})
			if lerr != nil {
				return nil, lerr
			}
			return json.Marshal(r.filterTools(serverName, rawList))
		}
		return client.Call(ctx, "tools/call", map[string]any{
			"name": tool, "arguments": arguments})
	default:
		stdio, err := mcpgateway.SpawnStdio(ctx, e.Command)
		if err != nil {
			return nil, err
		}
		defer stdio.Close()
		switch method {
		case "tools/list":
			rawTools, lerr := stdio.ListTools(ctx)
			if lerr != nil {
				return nil, lerr
			}
			blob, _ := json.Marshal(map[string]any{"tools": rawTools})
			return json.Marshal(r.filterTools(serverName, blob))
		default:
			return r.callToolStdio(ctx, e, tool, arguments)
		}
	}
}

// filteredTool mirrors the wire shape after capability filtering.
type filteredTool struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// filterTools applies the operator's explicit capability declarations to a
// tools/list payload: empty allowlist yields an empty tool set.
func (r *MCPServerRegistry) filterTools(serverName string, raw json.RawMessage) map[string]any {
	e := r.servers[serverName]
	var parsed struct {
		Tools []filteredTool `json:"tools"`
	}
	_ = json.Unmarshal(raw, &parsed)
	out := make([]filteredTool, 0, len(parsed.Tools))
	for _, t := range parsed.Tools {
		if e.AllowedTools[t.Name] {
			out = append(out, t)
		}
	}
	return map[string]any{"tools": out}
}

// callToolStdio performs tools/call on the spawned stdio server and returns
// the marshaled content envelope.
func (r *MCPServerRegistry) callToolStdio(ctx context.Context, e MCPEntry,
	tool string, arguments map[string]any) (json.RawMessage, error) {

	stdio, err := mcpgateway.SpawnStdio(ctx, e.Command)
	if err != nil {
		return nil, err
	}
	defer stdio.Close()
	text, cerr := stdio.CallTool(ctx, tool, arguments)
	if cerr != nil {
		return nil, cerr
	}
	return json.Marshal(map[string]any{"content": []map[string]string{
		{"type": "text", "text": text},
	}})
}

func applicationMustTerminalErrorWithCorrelation(nano int64, code domain.ProxyErrorCode, message string) error {
	te, err := domain.NewProxyTerminalError(code, message, fmt.Sprint(nano))
	if err != nil {
		return err
	}
	return te
}
