// OpenAI-compatible client surface (ROADMAP Phase 5.2). Consumed by coding
// agents (opencode, kilocode, plain curl) via base_url override + Bearer
// agentsk_… keys. Errors use the OpenAI envelope so clients render them
// without special-casing. Streaming endpoints arrive with Stage 5.3.
package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/rzv/agents-orchestrator/internal/application"
	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

const maxProxyRequestBody = 4 << 20 // 4 MiB ingress bound

type openAIError struct {
	Error struct {
		Message string `json:"message"`
		Type    string `json:"type"`
		Code    string `json:"code"`
	} `json:"error"`
}

func writeOpenAIError(w http.ResponseWriter, status int, errType, code, message string) {
	var body openAIError
	body.Error.Message = message
	body.Error.Type = errType
	body.Error.Code = code
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func proxyTerminalToHTTP(w http.ResponseWriter, err error) {
	if errors.Is(err, application.ErrUnauthorized) {
		writeOpenAIError(w, http.StatusUnauthorized, "invalid_request_error", "invalid_api_key",
			"invalid API key")
		return
	}
	var terminal *domain.ProxyTerminalError
	if errors.As(err, &terminal) {
		status := http.StatusBadGateway
		switch terminal.Code {
		case domain.ProxyErrAuthRequired:
			status = http.StatusUnauthorized
		case domain.ProxyErrAliasUnauthorized, domain.ProxyErrModelUnauthorized:
			status = http.StatusForbidden
		case domain.ProxyErrAliasUnknown:
			status = http.StatusNotFound
		case domain.ProxyErrRateLimitedClient:
			status = http.StatusTooManyRequests
		case domain.ProxyErrRateLimitedQuota, domain.ProxyErrNoHealthyCandidate,
			domain.ProxyErrUpstreamAuth, domain.ProxyErrUpstreamBadResponse,
			domain.ProxyErrBudgetExhausted, domain.ProxyErrStreamInterrupted:
			status = http.StatusBadGateway
		}
		writeOpenAIError(w, status, "proxy_error", string(terminal.Code), terminal.Message)
		return
	}
	writeOpenAIError(w, http.StatusInternalServerError, "internal_error", "internal", "unexpected gateway failure")
}

// requireRole resolves the bearer key and enforces a minimum role rank.
func (s *Server) requireRole(w http.ResponseWriter, r *http.Request, min string) (domain.ProxyClientKey, bool) {
	gateway := s.p1.ProxyGateway
	if gateway == nil {
		writeOpenAIError(w, http.StatusServiceUnavailable, "proxy_disabled", "proxy_disabled",
			"provider proxy is not enabled")
		return domain.ProxyClientKey{}, false
	}
	key, err := gateway.AuthenticateKey(r.Context(), bearerKey(r))
	if err != nil {
		writeOpenAIError(w, http.StatusUnauthorized, "invalid_request_error", "invalid_api_key",
			"invalid API key")
		return key, false
	}
	rank := map[string]int{domain.ProxyRoleViewer: 1,
		domain.ProxyRoleOperator: 2, domain.ProxyRoleAdmin: 3}
	have := rank[key.Role]
	if key.Role == "" {
		have = rank[domain.ProxyRoleOperator] // legacy rows predate roles
	}
	if have < rank[min] {
		writeOpenAIError(w, http.StatusForbidden, "proxy_error", "insufficient_role",
			"key role does not permit this operation")
		return key, false
	}
	return key, true
}

// bearerKey extracts the agentsk_ credential from Authorization header.
func bearerKey(r *http.Request) string {
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "Bearer ") {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
}

// handleProxyModels serves GET /v1/models filtered by the key's alias scope.
func (s *Server) handleProxyModels(w http.ResponseWriter, r *http.Request) {
	gateway, registry := s.proxy()
	if gateway == nil || registry == nil {
		writeOpenAIError(w, http.StatusServiceUnavailable, "proxy_disabled", "proxy_disabled",
			"provider proxy is not enabled")
		return
	}
	key, err := gateway.AuthenticateKey(r.Context(), bearerKey(r))
	if err != nil {
		writeOpenAIError(w, http.StatusUnauthorized, "invalid_request_error", "invalid_api_key",
			"invalid API key")
		return
	}
	type modelEntry struct {
		ID      string `json:"id"`
		Object  string `json:"object"`
		OwnedBy string `json:"owned_by"`
	}
	data := []modelEntry{}
	for _, alias := range registry.Aliases() {
		if !key.AliasAllowed(alias) {
			continue
		}
		data = append(data, modelEntry{ID: alias, Object: "model", OwnedBy: "agents-proxy"})
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": data})
}

type chatCompletionMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatCompletionRequest struct {
	Model     string                  `json:"model"`
	Messages  []chatCompletionMessage `json:"messages"`
	MaxTokens int64                   `json:"max_tokens"`
	Stream    bool                    `json:"stream"`
	// Unknown provider-specific fields are tolerated on the wire and ignored;
	// strictness belongs to our OWN config contract, not client payloads.
}

// handleProxyChatCompletions serves POST /v1/chat/completions (non-streaming).
func (s *Server) handleProxyChatCompletions(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireRole(w, r, domain.ProxyRoleOperator); !ok {
		return
	}
	gateway, _ := s.proxy()
	if gateway == nil {
		writeOpenAIError(w, http.StatusServiceUnavailable, "proxy_disabled", "proxy_disabled",
			"provider proxy is not enabled")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxProxyRequestBody+1))
	if err != nil || len(body) > maxProxyRequestBody {
		writeOpenAIError(w, http.StatusRequestEntityTooLarge, "invalid_request_error", "body_too_large",
			"request body exceeds size bound")
		return
	}
	var wire chatCompletionRequest
	if err := json.Unmarshal(body, &wire); err != nil {
		writeOpenAIError(w, http.StatusBadRequest, "invalid_request_error", "malformed_body",
			"request body is not valid JSON")
		return
	}
	if wire.Stream {
		s.handleProxyChatCompletionsStream(w, r, gateway, wire)
		return
	}
	messages := make([]ports.ProxyMessage, 0, len(wire.Messages))
	for _, m := range wire.Messages {
		messages = append(messages, ports.ProxyMessage{Role: m.Role, Content: m.Content})
	}
	result, err := gateway.Complete(r.Context(), bearerKey(r), application.ChatRequest{
		Model:           wire.Model,
		Messages:        messages,
		MaxOutputTokens: wire.MaxTokens,
	})
	if err != nil {
		proxyTerminalToHTTP(w, err)
		return
	}
	completionID := "chatcmpl-" + strings.TrimPrefix(result.CorrelationID, "corr-")
	response := map[string]any{
		"id":      completionID,
		"object":  "chat.completion",
		"created": time.Now().Unix(),
		"model":   result.Provider + "/" + result.Model,
		"choices": []map[string]any{{
			"index":         0,
			"message":       map[string]string{"role": "assistant", "content": result.Content},
			"finish_reason": "stop",
		}},
		"usage": map[string]int64{
			"prompt_tokens":     result.InputTokens,
			"completion_tokens": result.OutputTokens,
			"total_tokens":      result.InputTokens + result.OutputTokens,
		},
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(response)
}

// proxy returns the optional Stage-5.2 collaborators wired by bootstrap.
func (s *Server) proxy() (*application.Gateway, *application.ProxyRegistry) {
	if s.p1 == nil {
		return nil, nil
	}
	return s.p1.ProxyGateway, s.p1.ProxyRegistry
}

// handleProxyChatCompletionsStream writes the SSE body for stream:true
// requests using the canonical chat.completion.chunk wire format. Failover is
// owned by the gateway; once deltas were forwarded, an interruption becomes a
// documented error event followed by [DONE] (no silent replay).
func (s *Server) handleProxyChatCompletionsStream(w http.ResponseWriter, r *http.Request,
	gateway *application.Gateway, wire chatCompletionRequest) {

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeOpenAIError(w, http.StatusInternalServerError, "internal_error", "no_flusher",
			"streaming unsupported by this connection")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	sendChunk := func(payload map[string]any) error {
		data, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		if _, err := io.WriteString(w, "data: "+string(data)+"\n\n"); err != nil {
			return err
		}
		flusher.Flush()
		return nil
	}
	chunkBase := func() map[string]any {
		return map[string]any{"object": "chat.completion.chunk"}
	}

	result, streamErr := gateway.StreamComplete(r.Context(), bearerKey(r),
		application.ChatRequest{Model: wire.Model,
			Messages:        messagesFromWire(wire),
			MaxOutputTokens: wire.MaxTokens},
		func(delta string) error {
			payload := chunkBase()
			payload["choices"] = []map[string]any{{"index": 0,
				"delta": map[string]string{"content": delta}}}
			return sendChunk(payload)
		})
	if result != nil {
		base := chunkBase()
		base["id"] = "chatcmpl-" + strings.TrimPrefix(result.CorrelationID, "corr-")
		base["model"] = result.Provider + "/" + result.Model
		if streamErr == nil {
			final := chunkBase()
			final["id"] = base["id"]
			final["model"] = base["model"]
			final["choices"] = []map[string]any{{"index": 0,
				"delta":         map[string]string{},
				"finish_reason": "stop"}}
			_ = sendChunk(final)
		}
	}
	if streamErr != nil {
		var terminal *domain.ProxyTerminalError
		if errors.As(streamErr, &terminal) {
			errPayload := map[string]any{"error": map[string]string{
				"message": terminal.Message,
				"type":    "proxy_error",
				"code":    string(terminal.Code),
			}}
			if data, jerr := json.Marshal(errPayload); jerr == nil {
				_, _ = io.WriteString(w, "data: "+string(data)+"\n\n")
			}
		} else {
			writeOpenAIError(w, http.StatusInternalServerError, "internal_error", "internal",
				"unexpected gateway failure")
			return
		}
	}
	io.WriteString(w, "data: [DONE]\n\n")
	flusher.Flush()
}

func messagesFromWire(wire chatCompletionRequest) []ports.ProxyMessage {
	messages := make([]ports.ProxyMessage, 0, len(wire.Messages))
	for _, m := range wire.Messages {
		messages = append(messages, ports.ProxyMessage{Role: m.Role, Content: m.Content})
	}
	return messages
}

// handleProxyUsage serves GET /v1/usage for a client key: only that
// principal's records, metadata only (ROADMAP Phase 5.4 client views).
func (s *Server) handleProxyUsage(w http.ResponseWriter, r *http.Request) {
	gateway, _ := s.proxy()
	if gateway == nil {
		writeOpenAIError(w, http.StatusServiceUnavailable, "proxy_disabled", "proxy_disabled",
			"provider proxy is not enabled")
		return
	}
	key, err := gateway.AuthenticateKey(r.Context(), bearerKey(r))
	if err != nil {
		writeOpenAIError(w, http.StatusUnauthorized, "invalid_request_error", "invalid_api_key",
			"invalid API key")
		return
	}
	usage, err := gateway.UsageFor(r.Context(), key.Principal, 100)
	if err != nil {
		proxyTerminalToHTTP(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": usage})
}

// handleProxyAdminUsage serves GET /api/v1/proxy/admin/usage — the operator
// view spanning every principal (single-user local admin model).
func (s *Server) handleProxyAdminUsage(w http.ResponseWriter, r *http.Request) {
	gateway, _ := s.proxy()
	if gateway == nil {
		writeOpenAIError(w, http.StatusServiceUnavailable, "proxy_disabled", "proxy_disabled",
			"provider proxy is not enabled")
		return
	}
	limit := 100
	usage, err := gateway.AllUsage(r.Context(), limit)
	if err != nil {
		proxyTerminalToHTTP(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": usage})
}

// handlePrometheusMetrics renders the opt-in counter registry.
func (s *Server) handlePrometheusMetrics(w http.ResponseWriter, r *http.Request) {
	metrics := s.p1.ProxyMetrics
	if metrics == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	io.WriteString(w, metrics.Render())
}

// --- Phase 5.5: MCP gateway surface ---------------------------------------

// mcpContext resolves the key + registry pair for MCP routes and writes the
// OpenAI-style error on failure. Returns ok=false when the response is written.
func (s *Server) mcpContext(w http.ResponseWriter, r *http.Request) (
	domain.ProxyClientKey, string, bool) {

	gateway := s.p1.ProxyGateway
	registry := s.p1.MCPRegistry
	if gateway == nil || registry == nil {
		writeOpenAIError(w, http.StatusServiceUnavailable, "proxy_disabled", "proxy_disabled",
			"provider proxy is not enabled")
		return domain.ProxyClientKey{}, "", false
	}
	key, err := gateway.AuthenticateKey(r.Context(), bearerKey(r))
	if err != nil {
		writeOpenAIError(w, http.StatusUnauthorized, "invalid_request_error", "invalid_api_key",
			"invalid API key")
		return domain.ProxyClientKey{}, "", false
	}
	serverName := r.PathValue("server")
	entry := "mcp/" + serverName
	if !key.AliasAllowed(entry) {
		writeOpenAIError(w, http.StatusForbidden, "proxy_error", string(domain.ProxyErrAliasUnauthorized),
			"mcp server outside client scope")
		return key, serverName, false
	}
	if !registry.Enabled(serverName) {
		writeOpenAIError(w, http.StatusNotFound, "proxy_error",
			string(domain.ProxyErrMCPServerUnknown), "unknown or disabled mcp server")
		return key, serverName, false
	}
	if key.ProjectScope != "" && registry.ProjectScope(serverName) != "" &&
		key.ProjectScope != registry.ProjectScope(serverName) {
		writeOpenAIError(w, http.StatusForbidden, "proxy_error", string(domain.ProxyErrAliasUnauthorized),
			"mcp server bound to another project")
		return key, serverName, false
	}
	return key, serverName, true
}

// handleProxyMCPTools serves GET /v1/mcp/{server}/tools with the operator's
// allowlist applied (capability declarations are positive by default).
func (s *Server) handleProxyMCPTools(w http.ResponseWriter, r *http.Request) {
	registry := s.p1.MCPRegistry
	_, serverName, ok := s.mcpContext(w, r)
	if !ok {
		return
	}
	raw, err := registry.Dispatch(r.Context(), serverName, "tools/list", "", nil)
	if err != nil {
		proxyTerminalToHTTP(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(raw)
}

type mcpCallBody struct {
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments"`
}

// handleProxyMCPCall serves POST /v1/mcp/{server}/tools/call.
func (s *Server) handleProxyMCPCall(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireRole(w, r, domain.ProxyRoleOperator); !ok {
		return
	}
	registry := s.p1.MCPRegistry
	_, serverName, ok := s.mcpContext(w, r)
	if !ok {
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxProxyRequestBody+1))
	if err != nil || len(body) > maxProxyRequestBody {
		writeOpenAIError(w, http.StatusRequestEntityTooLarge, "invalid_request_error", "body_too_large",
			"request body exceeds size bound")
		return
	}
	var callBody mcpCallBody
	if json.Unmarshal(body, &callBody) != nil || strings.TrimSpace(callBody.Name) == "" {
		writeOpenAIError(w, http.StatusBadRequest, "invalid_request_error", "malformed_body",
			"body must contain tool name")
		return
	}
	if !registry.ToolAllowed(serverName, callBody.Name) {
		writeOpenAIError(w, http.StatusForbidden, "proxy_error", string(domain.ProxyErrMCPToolDenied),
			"tool outside the server allowlist")
		return
	}
	rawStart := time.Now()
	raw, err := registry.Dispatch(r.Context(), serverName, "tools/call", callBody.Name, callBody.Arguments)
	if s.p1.ProxyMetrics != nil {
		s.p1.ProxyMetrics.IncRequest("mcp:"+serverName, callBody.Name, statusOfErr(err))
	}
	if err != nil {
		proxyTerminalToHTTP(w, err)
		return
	}
	s.p1.ProxyKeys.AuditMCPCall(r.Context(), serverName, callBody.Name,
		time.Since(rawStart), len(callBody.Arguments))
	w.Header().Set("Content-Type", "application/json")
	w.Write(raw)
}

func statusOfErr(err error) string {
	if err != nil {
		return "failed"
	}
	return "ok"
}

// handleProxyAdminProviders serves GET /api/v1/proxy/admin/providers: the
// operator health view combining credential states with circuit-breaker
// snapshots (ROADMAP Phase 5.4 admin views).
func (s *Server) handleProxyAdminProviders(w http.ResponseWriter, r *http.Request) {
	if s.p1 == nil || s.p1.ProxyRegistry == nil || s.p1.ProxyGateway == nil {
		writeOpenAIError(w, http.StatusServiceUnavailable, "proxy_disabled", "proxy_disabled",
			"provider proxy is not enabled")
		return
	}
	statuses, err := s.p1.ProxyRegistry.Status(r.Context())
	if err != nil {
		proxyTerminalToHTTP(w, err)
		return
	}
	breakers := map[string]application.BreakerState{}
	for _, b := range s.p1.ProxyGateway.BreakerStates() {
		breakers[b.Provider] = b
	}
	type providerView struct {
		Name            string `json:"name"`
		BaseURL         string `json:"base_url"`
		Enabled         bool   `json:"enabled"`
		CredentialState string `json:"credential_state"`
		Breaker         string `json:"breaker"`
		FailStreak      int    `json:"fail_streak"`
	}
	out := make([]providerView, 0, len(statuses))
	for _, st := range statuses {
		view := providerView{Name: st.Name, BaseURL: st.BaseURL, Enabled: st.Enabled,
			CredentialState: st.CredentialState, Breaker: "closed"}
		if b, ok := breakers[st.Name]; ok {
			view.Breaker = b.State
			view.FailStreak = b.FailStreak
		}
		out = append(out, view)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": out})
}

// handleProxyAdminModels serves GET /api/v1/proxy/admin/providers/{name}/models —
// live discovery against the configured upstream ("any providers and their
// models": OpenRouter, Kilo Code API, opencode zen gateways, vLLM/Ollama...).
func (s *Server) handleProxyAdminModels(w http.ResponseWriter, r *http.Request) {
	if s.p1 == nil || s.p1.ProxyRegistry == nil || s.p1.ProxyGateway == nil {
		writeOpenAIError(w, http.StatusServiceUnavailable, "proxy_disabled", "proxy_disabled",
			"provider proxy is not enabled")
		return
	}
	providerName := r.PathValue("name")
	models, err := s.p1.ProxyGateway.DiscoveredModels(r.Context(), providerName)
	if err != nil {
		proxyTerminalToHTTP(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "provider": providerName,
		"data": models})
}
