// Package mcpgateway implements the Phase 5.5 MCP client: a stdlib-only
// JSON-RPC 2.0 client over two transports — stdio (external argv-only
// process, initialize handshake per spawn, process-group cancel) and
// stateless http (single POST per request). Servers are untrusted input:
// responses are size-bounded and never embedded in returned errors.
package mcpgateway

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/rzv/agents-orchestrator/internal/domain"
)

const (
	rpcTimeout        = 60 * time.Second
	maxRPCResponse    = 4 << 20
	maxStdioLine      = 1 << 20
	initializeTimeout = 15 * time.Second
)

type jsonRPCRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int64  `json:"id"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type jsonRPCNotification struct {
	JSONRPC string `json:"jsonrpc"`
	Method  string `json:"method"`
}

type jsonRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      *int64          `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

var errRPCTimeout = errors.New("mcp: upstream deadline exceeded")

// ToolDescription is one capability declared by a server.
type ToolDescription struct {
	Name        string
	Description string
}

func (t ToolDescription) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string]string{"name": t.Name, "description": t.Description})
}

// classify maps transport failures onto the stable taxonomy. MCP failures are
// never retryable across servers without operator action.
func classify(err error) error {
	var terminal *domain.ProxyTerminalError
	if errors.As(err, &terminal) {
		return err
	}
	terminal, terr := domain.NewProxyTerminalError(domain.ProxyErrMCPUpstreamFailure,
		"mcp server request failed", fmt.Sprint(time.Now().UnixNano()))
	if terr != nil {
		return err
	}
	return terminal
}

// HTTPClient talks to a stateless HTTP JSON-RPC endpoint.
type HTTPClient struct {
	baseURL string
	client  *http.Client
	bearer  []byte // vault-resolved material; nil when none
}

func NewHTTPClient(baseURL string, bearer []byte) (*HTTPClient, error) {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if !strings.HasPrefix(baseURL, "https://") && !isLoopback(baseURL) {
		return nil, fmt.Errorf("mcp: remote url must use https")
	}
	if bearer != nil {
		_ = bearer // used per-request below
	}
	return &HTTPClient{baseURL: baseURL, client: &http.Client{}, bearer: bearer}, nil
}

func isLoopback(raw string) bool {
	host := strings.TrimPrefix(raw, "http://")
	if i := strings.IndexAny(host, "/"); i >= 0 {
		host = host[:i]
	}
	if i := strings.LastIndexByte(host, ':'); i >= 0 {
		host = host[:i]
	}
	switch strings.Trim(host, "[]") {
	case "localhost", "127.0.0.1", "::1":
		return true
	default:
		return false
	}
}

// Call performs one JSON-RPC request over http.
func (c *HTTPClient) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	callCtx, cancel := context.WithTimeout(ctx, rpcTimeout)
	defer cancel()
	payload, err := json.Marshal(jsonRPCRequest{JSONRPC: "2.0", ID: 1, Method: method, Params: params})
	if err != nil {
		return nil, classify(err)
	}
	req, err := http.NewRequestWithContext(callCtx, http.MethodPost, c.baseURL, bytes.NewReader(payload))
	if err != nil {
		return nil, classify(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if len(c.bearer) > 0 {
		req.Header.Set("Authorization", "Bearer "+string(c.bearer))
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, classify(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxRPCResponse+1))
	if err != nil || len(body) > maxRPCResponse {
		return nil, classify(errors.New("response bound exceeded"))
	}
	if resp.StatusCode != http.StatusOK {
		return nil, classify(fmt.Errorf("http %d", resp.StatusCode))
	}
	var parsed jsonRPCResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, classify(errors.New("malformed rpc body"))
	}
	if parsed.Error != nil {
		return nil, classify(fmt.Errorf("rpc error"))
	}
	return parsed.Result, nil
}

// StdioClient owns one spawned MCP server process for a single logical call
// sequence (initialize → tools/* → shutdown). Spawning per request keeps
// restart reconciliation trivial; the ceiling is documented in ADR-017 notes.
type StdioClient struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *bufio.Scanner
	mu     sync.Mutex
	nextID int64
}

// SpawnStdio starts the server argv with a minimal environment and performs
// the MCP initialize handshake.
func SpawnStdio(ctx context.Context, argv []string) (*StdioClient, error) {
	if len(argv) == 0 || strings.TrimSpace(argv[0]) == "" {
		return nil, classify(errors.New("command required"))
	}
	for _, arg := range argv {
		if strings.ContainsRune(arg, '\x00') {
			return nil, classify(errors.New("argv contains NUL"))
		}
	}
	// The process is bound to the PARENT context: binding it to the
	// short-lived initialize timeout killed servers right after startup.
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "LANG=C", "LC_ALL=C"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, classify(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, classify(err)
	}
	cmd.Stderr = io.Discard // server diagnostics are untrusted; not persisted
	if err := cmd.Start(); err != nil {
		return nil, classify(fmt.Errorf("spawn: %w", err))
	}
	c := &StdioClient{cmd: cmd, stdin: stdin,
		stdout: bufio.NewScanner(stdout)}
	c.stdout.Buffer(make([]byte, 64*1024), maxStdioLine)
	shutdown := func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_, _ = cmd.Process.Wait()
	}
	initCtx, cancel := context.WithTimeout(ctx, initializeTimeout)
	defer cancel()
	if err := c.initialize(initCtx); err != nil {
		shutdown()
		return nil, err
	}
	go func() {
		<-ctx.Done()
		shutdown()
	}()
	return c, nil
}

func (c *StdioClient) send(v any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	line, err := json.Marshal(v)
	if err != nil {
		return classify(err)
	}
	if _, err := c.stdin.Write(append(line, '\n')); err != nil {
		return classify(err)
	}
	return nil
}

func (c *StdioClient) readResponse(ctx context.Context, wantID int64) (json.RawMessage, error) {
	done := make(chan struct{})
	var (
		res json.RawMessage
		err error
	)
	go func() {
		for c.stdout.Scan() {
			line := strings.TrimSpace(c.stdout.Text())
			if !strings.HasPrefix(line, "{") {
				continue // notifications/blank lines ignored
			}
			var resp jsonRPCResponse
			if json.Unmarshal([]byte(line), &resp) != nil || resp.ID == nil || *resp.ID != wantID {
				continue
			}
			if resp.Error != nil {
				err = classify(errors.New("rpc error"))
			} else {
				res = resp.Result
			}
			close(done)
			return
		}
		serr := c.stdout.Err()
		if serr == nil {
			serr = io.ErrUnexpectedEOF
		}
		err = classify(serr)
		close(done)
	}()
	select {
	case <-done:
		return res, err
	case <-ctx.Done():
		return nil, classify(ctx.Err())
	}
}

func (c *StdioClient) initialize(ctx context.Context) error {
	c.nextID = 1
	params := map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]string{"name": "agents-orchestrator", "version": "1"},
	}
	if err := c.send(jsonRPCRequest{JSONRPC: "2.0", ID: c.nextID, Method: "initialize", Params: params}); err != nil {
		return err
	}
	if _, err := c.readResponse(ctx, c.nextID); err != nil {
		return err
	}
	return c.send(jsonRPCNotification{JSONRPC: "2.0", Method: "notifications/initialized"})
}

// ListTools returns the server's declared tools.
func (c *StdioClient) ListTools(ctx context.Context) ([]ToolDescription, error) {
	c.nextID++
	if err := c.send(jsonRPCRequest{JSONRPC: "2.0", ID: c.nextID, Method: "tools/list"}); err != nil {
		return nil, err
	}
	raw, err := c.readResponse(ctx, c.nextID)
	if err != nil {
		return nil, err
	}
	return parseTools(raw)
}

// CallTool invokes one tool and returns its text content.
func (c *StdioClient) CallTool(ctx context.Context, tool string, arguments map[string]any) (string, error) {
	c.nextID++
	if err := c.send(jsonRPCRequest{JSONRPC: "2.0", ID: c.nextID,
		Method: "tools/call",
		Params: map[string]any{"name": tool, "arguments": arguments}}); err != nil {
		return "", err
	}
	raw, err := c.readResponse(ctx, c.nextID)
	if err != nil {
		return "", err
	}
	return parseToolResult(raw)
}

// Close terminates the spawned server group.
func (c *StdioClient) Close() {
	if c.cmd.Process != nil {
		_ = syscall.Kill(-c.cmd.Process.Pid, syscall.SIGKILL)
		_, _ = c.cmd.Process.Wait()
	}
}

// --- shared parsing -------------------------------------------------------

type toolsListResult struct {
	Tools []struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	} `json:"tools"`
}

func parseTools(raw json.RawMessage) ([]ToolDescription, error) {
	var parsed toolsListResult
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, classify(errors.New("malformed tools payload"))
	}
	out := make([]ToolDescription, 0, len(parsed.Tools))
	for _, tl := range parsed.Tools {
		if tl.Name != "" {
			out = append(out, ToolDescription{Name: tl.Name, Description: tl.Description})
		}
	}
	return out, nil
}

type toolCallResult struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	IsError bool `json:"isError"`
}

func parseToolResult(raw json.RawMessage) (string, error) {
	var parsed toolCallResult
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", classify(errors.New("malformed tool result"))
	}
	var b strings.Builder
	for _, part := range parsed.Content {
		if part.Type == "text" {
			b.WriteString(part.Text)
		}
	}
	return b.String(), nil
}
