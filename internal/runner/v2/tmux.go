package v2

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"
)

var _ Runner = (*TmuxRunner)(nil)

type TmuxRunner struct {
	mu       sync.Mutex
	sessions map[string]*tmuxSession
}

type tmuxSession struct {
	id         string
	tmuxName   string
	status     SessionStatus
	cancelled  bool
	logPath    string
	resultPath string
	tmpDir     string
}

type tmuxTTYConn struct {
	sessionName string
	closed      bool
	mu          sync.Mutex
}

func NewTmuxRunner() *TmuxRunner {
	return &TmuxRunner{sessions: make(map[string]*tmuxSession)}
}

func (r *TmuxRunner) Type() RunnerType { return RunnerTypeTmux }

func (r *TmuxRunner) Capabilities() RunnerCapabilities {
	return RunnerCapabilities{
		SupportsTTY:    true,
		SupportsReplay:  true,
		SupportsLogs:   true,
		SupportsCancel: true,
		SupportsAttach: true,
	}
}

func (r *TmuxRunner) Start(ctx context.Context, req *StartRequest) (*Session, error) {
	if req == nil {
		return nil, errors.New("start request is required")
	}
	if len(req.Command) == 0 {
		return nil, errors.New("command is required")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	id := req.SessionID
	if id == "" {
		id = fmt.Sprintf("tmux-%d", time.Now().UnixNano())
	}
	tmuxName := fmt.Sprintf("exec-%s", id)

	tmpDir, err := os.MkdirTemp("", "tmux-"+id)
	if err != nil {
		return nil, fmt.Errorf("create temp dir: %w", err)
	}
	if err := os.Chmod(tmpDir, 0700); err != nil {
		os.RemoveAll(tmpDir)
		return nil, fmt.Errorf("chmod temp dir: %w", err)
	}

	logPath := filepath.Join(tmpDir, "session.log")
	if req.LogPath != "" {
		logPath = req.LogPath
	}

	if err := os.MkdirAll(filepath.Dir(logPath), 0755); err != nil {
		os.RemoveAll(tmpDir)
		return nil, fmt.Errorf("create log dir: %w", err)
	}
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		os.RemoveAll(tmpDir)
		return nil, fmt.Errorf("create log file: %w", err)
	}
	logFile.Close()

	args := append([]string{"new-session", "-d", "-s", tmuxName}, req.Command...)
	cmd := exec.CommandContext(ctx, "tmux", args...)
	if req.Workdir != "" {
		cmd.Dir = req.Workdir
	}
	resultPath := req.ResultPath
	if resultPath == "" {
		resultPath = filepath.Join(tmpDir, "result.json")
	}
	cmd.Env = buildChildEnv(req.Env, resultPath)
	if err := cmd.Run(); err != nil {
		os.RemoveAll(tmpDir)
		return nil, fmt.Errorf("tmux new-session: %w", err)
	}

	pipeCmd := exec.Command("tmux", "pipe-pane", "-o", "-t", tmuxName, "cat >> '"+logPath+"'")
	_ = pipeCmd.Run()

	sess := &tmuxSession{
		id:         id,
		tmuxName:   tmuxName,
		logPath:    logPath,
		resultPath: resultPath,
		tmpDir:     tmpDir,
		status:     SessionStatus{Phase: "running", Activity: "tmux_session_created"},
	}
	r.sessions[id] = sess
	r.persistSessionMeta(projectSlug(req.ProjectID), id, tmuxName, resultPath, logPath)
	return &Session{ID: id, RunnerType: RunnerTypeTmux, StartedAt: time.Now(), LogPath: logPath}, nil
}

func (r *TmuxRunner) StartV2(ctx context.Context, req *StartRequestV2) (*Session, error) {
	return StartWithV2(ctx, r, req)
}

func (r *TmuxRunner) Status(ctx context.Context, sessionID string) (*SessionStatus, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if sessionID == "" {
		return nil, errors.New("session id is required")
	}
	sess, ok := r.sessions[sessionID]
	if !ok {
		return nil, fmt.Errorf("session %q not found", sessionID)
	}
	s := sess.status
	return &s, nil
}

func (r *TmuxRunner) Logs(ctx context.Context, sessionID string, follow bool) (io.ReadCloser, error) {
	r.mu.Lock()
	if sessionID == "" {
		r.mu.Unlock()
		return nil, errors.New("session id is required")
	}
	sess, ok := r.sessions[sessionID]
	r.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("session %q not found", sessionID)
	}
	if sess.tmuxName == "" {
		return nil, fmt.Errorf("no tmux session name for %q", sessionID)
	}

	if sess.logPath != "" {
		if _, err := os.Stat(sess.logPath); err == nil {
			f, err := os.Open(sess.logPath)
			if err == nil {
				return f, nil
			}
		}
	}

	cmd := exec.CommandContext(ctx, "tmux", "capture-pane", "-t", sess.tmuxName, "-p", "-S", "-")
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("tmux capture-pane: %w", err)
	}
	return io.NopCloser(bytes.NewReader(out)), nil
}

func (r *TmuxRunner) Cancel(ctx context.Context, sessionID string, signal string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if sessionID == "" {
		return errors.New("session id is required")
	}
	sess, ok := r.sessions[sessionID]
	if !ok {
		return fmt.Errorf("session %q not found", sessionID)
	}
	if sess.cancelled {
		return nil
	}
	sess.cancelled = true

	if signal != "SIGKILL" {
		_ = exec.Command("tmux", "send-keys", "-t", sess.tmuxName, "C-c").Run()
		time.Sleep(100 * time.Millisecond)
	}
	_ = exec.Command("tmux", "kill-session", "-t", sess.tmuxName).Run()
	return nil
}

func (r *TmuxRunner) Attach(ctx context.Context, sessionID string) (TTYConn, error) {
	r.mu.Lock()
	if sessionID == "" {
		r.mu.Unlock()
		return nil, errors.New("session id is required")
	}
	sess, ok := r.sessions[sessionID]
	r.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("session %q not found", sessionID)
	}
	return &tmuxTTYConn{sessionName: sess.tmuxName}, nil
}

func (r *TmuxRunner) Cleanup(ctx context.Context, sessionID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if sessionID == "" {
		return errors.New("session id is required")
	}
	sess, ok := r.sessions[sessionID]
	if ok {
		_ = exec.Command("tmux", "kill-session", "-t", sess.tmuxName).Run()
		if sess.tmpDir != "" {
			os.RemoveAll(sess.tmpDir)
		}
	}
	delete(r.sessions, sessionID)
	removeSessionState(sessionID)
	return nil
}

type tmuxSessionMeta struct {
	SessionID  string `json:"session_id"`
	TmuxName   string `json:"tmux_name"`
	ResultPath string `json:"result_path"`
	LogPath    string `json:"log_path"`
	StartedAt  string `json:"started_at"`
}

func (r *TmuxRunner) persistSessionMeta(slug, sessionID, tmuxName, resultPath, logPath string) {
	meta := tmuxSessionMeta{
		SessionID:  sessionID,
		TmuxName:   tmuxName,
		ResultPath: resultPath,
		LogPath:    logPath,
		StartedAt:  time.Now().UTC().Format(time.RFC3339Nano),
	}
	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return
	}
	_ = writeSessionMetaFile(slug, sessionID, data)
}

func (r *TmuxRunner) Reconcile(ctx context.Context, sessionID string) (*ReconcileResult, error) {
	if sessionID == "" {
		return nil, errors.New("session id is required")
	}

	r.mu.Lock()
	sess, ok := r.sessions[sessionID]
	r.mu.Unlock()

	var tmuxName, resultPath, logPath string
	if ok {
		tmuxName = sess.tmuxName
		resultPath = sess.resultPath
		logPath = sess.logPath
	} else {
		if raw, err := loadSessionMetaFile(sessionID); err == nil {
			var meta tmuxSessionMeta
			if json.Unmarshal(raw, &meta) == nil {
				tmuxName = meta.TmuxName
				resultPath = meta.ResultPath
				logPath = meta.LogPath
			}
		}
		if tmuxName == "" {
			// tmux session names are deterministic; derive as a fallback.
			tmuxName = fmt.Sprintf("exec-%s", sessionID)
		}
	}

	hasSession := exec.CommandContext(ctx, "tmux", "has-session", "-t", tmuxName).Run() == nil

	resultExists := false
	if resultPath != "" {
		if _, err := os.Stat(resultPath); err == nil {
			resultExists = true
		}
	}

	logStale := false
	if logPath != "" {
		if info, err := os.Stat(logPath); err == nil {
			if time.Since(info.ModTime()) > 30*time.Second {
				logStale = true
			}
		} else {
			logStale = true
		}
	}

	if !hasSession {
		if resultExists {
			return &ReconcileResult{
				Found:    ok,
				Status:   ReconcileStatusCompleted,
				Phase:    "completed",
				Activity: "process_exited",
			}, nil
		}
		return &ReconcileResult{
			Found:    ok,
			Status:   ReconcileStatusFailed,
			Phase:    "failed",
			Activity: "session_lost",
			Detail:   "tmux session gone and no result file",
		}, nil
	}

	if logStale {
		return &ReconcileResult{
			Found:    ok,
			Status:   ReconcileStatusRunning,
			Phase:    "running",
			Activity: "stale_heartbeat",
		}, nil
	}

	return &ReconcileResult{
		Found:    ok,
		Status:   ReconcileStatusRunning,
		Phase:    "running",
		Activity: "active",
	}, nil
}

func (c *tmuxTTYConn) Read(p []byte) (n int, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return 0, io.EOF
	}
	out, err := exec.Command("tmux", "capture-pane", "-t", c.sessionName, "-p", "-S", "-").Output()
	if err != nil {
		return 0, err
	}
	return copy(p, out), nil
}

func (c *tmuxTTYConn) Write(p []byte) (n int, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return 0, io.ErrClosedPipe
	}
	if err := exec.Command("tmux", "send-keys", "-t", c.sessionName, string(p)).Run(); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (c *tmuxTTYConn) Resize(cols, rows uint16) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return io.ErrClosedPipe
	}
	return exec.Command("tmux", "resize-pane", "-t", c.sessionName, "-x", fmt.Sprintf("%d", cols), "-y", fmt.Sprintf("%d", rows)).Run()
}

func (c *tmuxTTYConn) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	return nil
}