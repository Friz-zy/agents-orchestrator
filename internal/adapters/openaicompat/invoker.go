// Package openaicompat implements the OpenAI-compatible provider adapter
// (ROADMAP Phase 5.1: "beginning with OpenAI-compatible request/streaming
// APIs") using only the standard library. Provider responses are untrusted:
// bodies are size-bounded, never embedded in returned errors, and streaming
// input is parsed line-by-line with a bounded scanner.
package openaicompat

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

const (
	defaultCallTimeout = 120 * time.Second
	maxResponseBody    = 8 << 20 // 8 MiB cap on upstream payloads
	maxSSELine         = 1 << 20
)

// Invoker is one connection to an OpenAI-compatible upstream.
type Invoker struct {
	baseURL string
	client  *http.Client
}

// New returns an Invoker for the validated base URL. Remote upstreams must
// use https; plain http is accepted exclusively for loopback hosts so local
// engines (vLLM, Ollama) and conformance tests work without TLS ceremony.
func New(baseURL string) (*Invoker, error) {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	u, err := url.Parse(baseURL)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("openaicompat: invalid base url")
	}
	switch {
	case u.Scheme == "https":
	case u.Scheme == "http" && isLoopbackHost(u):
	default:
		return nil, fmt.Errorf("openaicompat: remote base url must use https")
	}
	return &Invoker{baseURL: baseURL, client: &http.Client{}}, nil
}

// isLoopbackHost reports whether the URL host targets the local machine.
func isLoopbackHost(u *url.URL) bool {
	switch u.Hostname() {
	case "localhost", "127.0.0.1", "::1":
		return true
	default:
		return false
	}
}

func (i *Invoker) postChatCompletions(ctx context.Context, credential []byte, body []byte) ([]byte, httpMeta, error) {
	callCtx, cancel := context.WithTimeout(ctx, defaultCallTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(callCtx, http.MethodPost, i.baseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, httpMeta{}, fmt.Errorf("openaicompat: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+string(credential))
	resp, err := i.client.Do(req)
	if err != nil {
		return nil, httpMeta{}, classifyTransport(err)
	}
	defer resp.Body.Close()
	meta := httpMeta{status: resp.StatusCode}
	payload, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBody+1))
	if err != nil {
		return nil, meta, classifyRead(err)
	}
	if len(payload) > maxResponseBody {
		return nil, meta, &classifiedError{code: domain.ProxyErrUpstreamBadResponse, retryable: false,
			message: "upstream response exceeds size bound"}
	}
	meta.contentType = resp.Header.Get("Content-Type")
	// Centralized status classification: callers parse bodies only for 2xx.
	if meta.status < 200 || meta.status > 299 {
		return nil, meta, classifyStatus(meta.status, meta.contentType)
	}
	return payload, meta, nil
}

type httpMeta struct {
	status      int
	contentType string
}

type classifiedError struct {
	code      domain.ProxyErrorCode
	retryable bool
	message   string
	upstream  bool // true when derived from an upstream HTTP status
}

func (e *classifiedError) Error() string { return "openaicompat: " + e.message }

// TerminalCode exposes the normalized code to routing layers.
func (e *classifiedError) TerminalCode() domain.ProxyErrorCode { return e.code }

// Retryable reports whether routing may try the next candidate.
func (e *classifiedError) Retryable() bool { return e.retryable }

func classifyTransport(err error) error {
	if errors.Is(err, context.Canceled) {
		return &classifiedError{code: domain.ProxyErrUpstreamBadResponse, retryable: false,
			message: "request canceled"}
	}
	return &classifiedError{code: domain.ProxyErrNoHealthyCandidate, retryable: true,
		message: "upstream unreachable"}
}

func classifyRead(err error) error {
	return &classifiedError{code: domain.ProxyErrUpstreamBadResponse, retryable: false,
		message: "upstream response read failed"}
}

// classifyStatus maps upstream HTTP statuses onto the stable taxonomy. Body
// text is deliberately discarded — sanitized terminal messages only.
func classifyStatus(status int, contentType string) *classifiedError {
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return &classifiedError{code: domain.ProxyErrUpstreamAuth, retryable: false,
			message: fmt.Sprintf("upstream rejected credentials (http %d)", status), upstream: true}
	case http.StatusTooManyRequests:
		return &classifiedError{code: domain.ProxyErrRateLimitedQuota, retryable: true,
			message: fmt.Sprintf("upstream rate limited (http %d)", status), upstream: true}
	}
	if status >= 500 {
		return &classifiedError{code: domain.ProxyErrNoHealthyCandidate, retryable: true,
			message: fmt.Sprintf("upstream server error (http %d)", status), upstream: true}
	}
	return &classifiedError{code: domain.ProxyErrUpstreamBadResponse, retryable: false,
		message: fmt.Sprintf("unexpected upstream status (http %d, %s)", status, contentFamily(contentType)), upstream: true}
}

func contentFamily(ct string) string {
	if i := strings.IndexByte(ct, ';'); i >= 0 {
		ct = ct[:i]
	}
	return strings.TrimSpace(strings.ToLower(ct))
}

type chatCompletionResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
	Usage struct {
		PromptTokens        int64 `json:"prompt_tokens"`
		CompletionTokens    int64 `json:"completion_tokens"`
		PromptTokensDetails struct {
			CachedTokens int64 `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
	} `json:"usage"`
}

// Invoke performs one non-streaming chat completion.
func (i *Invoker) Invoke(ctx context.Context, req ports.ProviderInvocationRequest, credential []byte) (ports.ProviderInvocationResult, error) {
	if err := req.Validate(); err != nil {
		return ports.ProviderInvocationResult{}, fmt.Errorf("openaicompat: %w", err)
	}
	messages := make([]map[string]string, 0, len(req.Messages))
	for _, m := range req.Messages {
		messages = append(messages, map[string]string{"role": m.Role, "content": m.Content})
	}
	body := map[string]any{"model": req.Model, "messages": messages}
	if req.MaxOutputTokens > 0 {
		body["max_tokens"] = req.MaxOutputTokens
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return ports.ProviderInvocationResult{}, fmt.Errorf("openaicompat: encode: %w", err)
	}
	started := time.Now()
	payload, meta, err := i.postChatCompletions(ctx, credential, encoded)
	if err != nil {
		return ports.ProviderInvocationResult{}, err
	}
	var parsed chatCompletionResponse
	if err := json.Unmarshal(payload, &parsed); err != nil {
		return ports.ProviderInvocationResult{}, &classifiedError{code: domain.ProxyErrUpstreamBadResponse,
			retryable: false, message: fmt.Sprintf("malformed upstream body (http %d)", meta.status)}
	}
	if len(parsed.Choices) == 0 {
		return ports.ProviderInvocationResult{}, &classifiedError{code: domain.ProxyErrUpstreamBadResponse,
			retryable: false, message: "upstream returned no choices"}
	}
	return ports.ProviderInvocationResult{
		Content:       parsed.Choices[0].Message.Content,
		InputTokens:   parsed.Usage.PromptTokens,
		OutputTokens:  parsed.Usage.CompletionTokens,
		CachedTokens:  parsed.Usage.PromptTokensDetails.CachedTokens,
		LatencyMillis: time.Since(started).Milliseconds(),
		UsageReported: parsed.Usage.PromptTokens > 0 || parsed.Usage.CompletionTokens > 0,
	}, nil
}

type streamChunk struct {
	Choices []struct {
		Delta struct {
			Content string `json:"content"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens     int64 `json:"prompt_tokens"`
		CompletionTokens int64 `json:"completion_tokens"`
	} `json:"usage"`
}

// InvokeStream consumes an SSE stream and forwards normalized deltas. A
// missing [DONE] terminator or a broken body yields a classified
// interrupted-stream failure; the caller decides failover policy (routing may
// not replay once bytes were forwarded).
func (i *Invoker) InvokeStream(ctx context.Context, req ports.ProviderInvocationRequest, credential []byte, onEvent func(ports.ProviderStreamEvent) error) error {
	if err := req.Validate(); err != nil {
		return fmt.Errorf("openaicompat: %w", err)
	}
	messages := make([]map[string]string, 0, len(req.Messages))
	for _, m := range req.Messages {
		messages = append(messages, map[string]string{"role": m.Role, "content": m.Content})
	}
	body := map[string]any{"model": req.Model, "messages": messages, "stream": true}
	if req.MaxOutputTokens > 0 {
		body["max_tokens"] = req.MaxOutputTokens
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("openaicompat: encode: %w", err)
	}
	callCtx, cancel := context.WithTimeout(ctx, defaultCallTimeout)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(callCtx, http.MethodPost, i.baseURL+"/chat/completions", bytes.NewReader(encoded))
	if err != nil {
		return fmt.Errorf("openaicompat: build request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+string(credential))
	httpReq.Header.Set("Accept", "text/event-stream")
	resp, err := i.client.Do(httpReq)
	if err != nil {
		return classifyTransport(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		io.Copy(io.Discard, io.LimitReader(resp.Body, maxResponseBody))
		return classifyStatus(resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 64*1024), maxSSELine)
	// forwarded tracks whether any delta reached the caller; post-delivery
	// breaks are surfaced as interrupted even though the adapter cannot know
	// the client-side replay policy.
	forwarded := false
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" {
			continue
		}
		if data == "[DONE]" {
			return onEvent(ports.ProviderStreamEvent{Finished: true})
		}
		var chunk streamChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			return onEvent(ports.ProviderStreamEvent{Finished: true, Error_Code: domain.ProxyErrUpstreamBadResponse})
		}
		for _, choice := range chunk.Choices {
			if choice.Delta.Content == "" {
				continue
			}
			forwarded = true
			if err := onEvent(ports.ProviderStreamEvent{Delta: choice.Delta.Content}); err != nil {
				return err
			}
			_ = forwarded
		}
	}
	if serr := scanner.Err(); serr != nil {
		// Transport-level break: report interrupted to the caller through the
		// event, and surface the classified failure for routing decisions.
		_ = onEvent(ports.ProviderStreamEvent{Finished: true,
			Error_Code: domain.ProxyErrStreamInterrupted})
		return &classifiedError{code: domain.ProxyErrUpstreamBadResponse, retryable: false,
			message: "upstream stream broke before completion"}
	}
	// Clean EOF without [DONE] is a protocol violation: interrupted.
	return onEvent(ports.ProviderStreamEvent{Finished: true,
		Error_Code: domain.ProxyErrStreamInterrupted})
}

// ListModels reads the /models discovery endpoint and returns model ids. It
// satisfies ports.ProviderDiscovery for registry-driven discovery.
func (i *Invoker) ListModels(ctx context.Context, credential []byte,
) ([]ports.ProviderModelInfo, error) {
	callCtx, cancel := context.WithTimeout(ctx, defaultCallTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(callCtx, http.MethodGet, i.baseURL+"/models", nil)
	if err != nil {
		return nil, fmt.Errorf("openaicompat: build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+string(credential))
	resp, err := i.client.Do(req)
	if err != nil {
		return nil, classifyTransport(err)
	}
	defer resp.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBody+1))
	if err != nil {
		return nil, classifyRead(err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, classifyStatus(resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	var parsed struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(payload, &parsed); err != nil {
		return nil, &classifiedError{code: domain.ProxyErrUpstreamBadResponse, retryable: false,
			message: "malformed discovery body"}
	}
	out := make([]ports.ProviderModelInfo, 0, len(parsed.Data))
	for _, m := range parsed.Data {
		if m.ID != "" {
			out = append(out, ports.ProviderModelInfo{Provider: "openai-compatible",
				Model: m.ID, Enabled: true})
		}
	}
	return out, nil
}
