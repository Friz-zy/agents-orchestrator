package v2

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

var _ Runner = (*ShellRunner)(nil)

type ShellRunner struct {
	mu       sync.Mutex
	sessions map[string]*shellSession
}

type shellSession struct {
	id        string
	cmd       *exec.Cmd
	status    SessionStatus
	cancelled bool
	logPath   string
	stateDir  string
	tmpDir    string
	stdoutBuf bytes.Buffer
	stderrBuf bytes.Buffer
	seq       atomic.Uint64
}

func NewShellRunner() *ShellRunner {
	return &ShellRunner{sessions: make(map[string]*shellSession)}
}

func (r *ShellRunner) Type() RunnerType { return RunnerTypeShell }
func (r *ShellRunner) Capabilities() RunnerCapabilities {
	return RunnerCapabilities{
		SupportsResultFile: true,
		SupportsSecretsEnv: true,
	}
}

func (r *ShellRunner) Start(ctx context.Context, req *StartRequest) (*Session, error) {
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
		id = fmt.Sprintf("shell-%d", time.Now().UnixNano())
	}

	tmpDir, err := os.MkdirTemp("", "shell-runner")
	if err != nil {
		return nil, fmt.Errorf("create temp dir: %w", err)
	}
	if err := os.Chmod(tmpDir, 0700); err != nil {
		os.RemoveAll(tmpDir)
		return nil, fmt.Errorf("chmod temp dir: %w", err)
	}

	stateDir := filepath.Join(tmpDir, "state")
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		os.RemoveAll(tmpDir)
		return nil, fmt.Errorf("create state dir: %w", err)
	}

	var logFile *os.File
	logPath := ""
	if req.LogSink == nil {
		logPath = filepath.Join(tmpDir, "stream.log")
		logFile, err = os.Create(logPath)
		if err != nil {
			os.RemoveAll(tmpDir)
			return nil, fmt.Errorf("create log file: %w", err)
		}
	}

	resultPath := req.ResultPath
	if resultPath == "" {
		resultPath = filepath.Join(stateDir, "result.json")
	}

	cmd := exec.CommandContext(ctx, req.Command[0], req.Command[1:]...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Env = buildChildEnv(req.Env, resultPath)
	cmd.Stdin = nil

	if req.Workdir != "" {
		cmd.Dir = req.Workdir
	}

	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		if logFile != nil { logFile.Close() }
		os.RemoveAll(tmpDir)
		return nil, fmt.Errorf("create stdout pipe: %w", err)
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		if logFile != nil { logFile.Close() }
		os.RemoveAll(tmpDir)
		return nil, fmt.Errorf("create stderr pipe: %w", err)
	}

	sess := &shellSession{
		id:       id,
		cmd:      cmd,
		logPath:  logPath,
		stateDir: stateDir,
		tmpDir:   tmpDir,
	}
	sess.status = SessionStatus{Phase: "starting", Activity: "spawning"}
	sess.status = SessionStatus{Phase: "running", Activity: "process_started"}

	if err := cmd.Start(); err != nil {
		if logFile != nil {
			logFile.Close()
		}
		os.RemoveAll(tmpDir)
		return nil, fmt.Errorf("shell start: %w", err)
	}

	r.sessions[id] = sess

	r.persistSessionMeta(projectSlug(req.ProjectID), id, cmd.Process.Pid, stateDir, resultPath, logPath)

	heartbeatStop := make(chan struct{})
	go r.heartbeat(cmd, sess, heartbeatStop)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
	streamCopy(logFile, &sess.stdoutBuf, stdoutPipe, "o", &sess.seq, sess.stateDir, req.LogSink)
	}()
	go func() {
		defer wg.Done()
	streamCopy(logFile, &sess.stderrBuf, stderrPipe, "e", &sess.seq, sess.stateDir, req.LogSink)
	}()

	go func() {
		wg.Wait()
		_ = cmd.Wait()
		close(heartbeatStop)
		if logFile != nil { logFile.Close() }

		r.mu.Lock()
		exitCode := 0
		if cmd.ProcessState != nil {
			if ws, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); ok {
				exitCode = ws.ExitStatus()
			}
		}
		switch {
		case sess.cancelled:
			sess.status = SessionStatus{Phase: "canceled", Activity: "process_terminated"}
		case exitCode == 0:
			sess.status = SessionStatus{Phase: "completed", Activity: "process_exited"}
		default:
			sess.status = SessionStatus{Phase: "failed", Activity: "process_exited", Detail: fmt.Sprintf("exit_code=%d", exitCode)}
		}
		r.mu.Unlock()

		resultStatus := resultStatusFromPhase(sess.status.Phase)
		writeResultFile(resultPath, id, req.StepID, resultStatus, sess.status)
	}()

	return &Session{ID: id, RunnerType: RunnerTypeShell, PID: cmd.Process.Pid, StartedAt: time.Now(), LogPath: sess.logPath}, nil
}

func (r *ShellRunner) StartV2(ctx context.Context, req *StartRequestV2) (*Session, error) {
	return StartWithV2(ctx, r, req)
}

func (r *ShellRunner) heartbeat(cmd *exec.Cmd, sess *shellSession, stop <-chan struct{}) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			r.mu.Lock()
			if sess.status.Phase == "running" {
				sess.status = SessionStatus{Phase: "running", Activity: "heartbeat_" + time.Now().UTC().Format(time.RFC3339)}
			}
			r.mu.Unlock()

			if cmd.Process != nil {
				hb := heartbeatData{
					Timestamp: time.Now().UTC().Format(time.RFC3339Nano),
					PID:       cmd.Process.Pid,
					Phase:     sess.status.Phase,
					Activity:  sess.status.Activity,
				}
				data, err := json.Marshal(hb)
				if err == nil {
					tmpFile := filepath.Join(sess.stateDir, "heartbeat.tmp")
					hbFile := filepath.Join(sess.stateDir, "heartbeat.json")
					if os.WriteFile(tmpFile, data, 0600) == nil {
						os.Rename(tmpFile, hbFile)
					}
				}
			}
		}
	}
}

type heartbeatData struct {
	Timestamp string `json:"timestamp"`
	PID       int    `json:"pid"`
	Phase     string `json:"phase"`
	Activity  string `json:"activity"`
}

type shellSessionMeta struct {
	SessionID  string `json:"session_id"`
	PID        int    `json:"pid"`
	StateDir   string `json:"state_dir"`
	ResultPath string `json:"result_path"`
	LogPath    string `json:"log_path"`
	StartedAt  string `json:"started_at"`
}

func (r *ShellRunner) persistSessionMeta(slug, sessionID string, pid int, stateDir, resultPath, logPath string) {
	meta := shellSessionMeta{
		SessionID:  sessionID,
		PID:        pid,
		StateDir:   stateDir,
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

func reconcileStatusFromPhase(phase string) string {
	switch phase {
	case "running":
		return ReconcileStatusRunning
	case "completed":
		return ReconcileStatusCompleted
	case "failed":
		return ReconcileStatusFailed
	case "canceled":
		return ReconcileStatusFailed
	default:
		return ReconcileStatusUnknown
	}
}

func reconcileStatusFromResult(status string) string {
	switch status {
	case "success":
		return ReconcileStatusCompleted
	case "failure", "canceled", "timed_out":
		return ReconcileStatusFailed
	case "needs_input":
		return ReconcileStatusRunning
	default:
		return ReconcileStatusUnknown
	}
}

// Reconcile reconstructs the status of a shell session, surviving process
// restarts by consulting persisted session metadata on disk.
func (r *ShellRunner) Reconcile(ctx context.Context, sessionID string) (*ReconcileResult, error) {
	if sessionID == "" {
		return nil, errors.New("session id is required")
	}

	r.mu.Lock()
	sess, ok := r.sessions[sessionID]
	r.mu.Unlock()
	if ok {
		st := sess.status
		return &ReconcileResult{
			Found:    true,
			Status:   reconcileStatusFromPhase(st.Phase),
			Phase:    st.Phase,
			Activity: st.Activity,
			Detail:   st.Detail,
		}, nil
	}

	// Not in memory: load persisted metadata.
	raw, err := loadSessionMetaFile(sessionID)
	if err != nil {
		return &ReconcileResult{
			Found:    false,
			Status:   ReconcileStatusUnknown,
			Phase:    ReconcileStatusUnknown,
			Activity: "session_not_in_memory",
			Detail:   fmt.Sprintf("no session meta: %v", err),
		}, nil
	}
	var meta shellSessionMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return &ReconcileResult{
			Found:    false,
			Status:   ReconcileStatusUnknown,
			Phase:    ReconcileStatusUnknown,
			Activity: "session_meta_unparseable",
			Detail:   fmt.Sprintf("parse session meta: %v", err),
		}, nil
	}

	// Check heartbeat freshness.
	hbPath := filepath.Join(meta.StateDir, "heartbeat.json")
	if hbData, hbErr := os.ReadFile(hbPath); hbErr == nil {
		var hb heartbeatData
		if json.Unmarshal(hbData, &hb) == nil {
			if ts, perr := time.Parse(time.RFC3339Nano, hb.Timestamp); perr == nil {
				if time.Since(ts) < 30*time.Second {
					return &ReconcileResult{
						Found:    true,
						Status:   ReconcileStatusRunning,
						Phase:    "running",
						Activity: "heartbeat_recent",
					}, nil
				}
			}
		}
	}

	// Heartbeat stale or missing: check whether the PID is still alive.
	if meta.PID > 0 {
		if err := syscall.Kill(meta.PID, 0); err == nil {
			return &ReconcileResult{
				Found:    true,
				Status:   ReconcileStatusRunning,
				Phase:    "running",
				Activity: "process_alive",
				Detail:   "heartbeat stale but pid alive",
			}, nil
		}
	}

	// PID is dead: consult the result file.
	if meta.ResultPath != "" {
		if _, err := os.Stat(meta.ResultPath); err == nil {
			if data, rerr := os.ReadFile(meta.ResultPath); rerr == nil {
				var rf resultFile
				if json.Unmarshal(data, &rf) == nil && rf.Status != "" {
					st := reconcileStatusFromResult(rf.Status)
					return &ReconcileResult{
						Found:    true,
						Status:   st,
						Phase:    st,
						Activity: "result_file_present",
						Detail:   rf.Status,
					}, nil
				}
			}
			return &ReconcileResult{
				Found:    true,
				Status:   ReconcileStatusCompleted,
				Phase:    "completed",
				Activity: "result_file_present",
				Detail:   "result file present but unparseable",
			}, nil
		}
	}

	// No heartbeat, dead PID, no result file.
	return &ReconcileResult{
		Found:    true,
		Status:   ReconcileStatusFailed,
		Phase:    "failed",
		Activity: "process_dead",
		Detail:   "pid dead and no result file",
	}, nil
}

func streamCopy(logFile io.Writer, buf *bytes.Buffer, r io.Reader, streamType string, seq *atomic.Uint64, stateDir string, sink func(string, string) error) {
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		n := seq.Add(1)
		line := scanner.Text()
		if sink != nil {
			// The sink is deliberately invoked before any runner-owned durable
			// write so callers can redact secrets before persistence.
			_ = sink(streamType, line)
		}
		ts := time.Now().UTC().Format(time.RFC3339Nano)
		record := fmt.Sprintf("%s|%d|%s|%s\n", streamType, n, ts, line)
		if logFile != nil {
			fmt.Fprint(logFile, record)
		}
		fmt.Fprint(buf, line+"\n")
	}
}

func resultStatusFromPhase(phase string) string {
	switch phase {
	case "completed":
		return "success"
	case "failed":
		return "failure"
	case "canceled":
		return "canceled"
	default:
		return "unknown"
	}
}

type resultFile struct {
	SchemaVersion int                    `json:"schema_version"`
	SessionID     string                 `json:"session_id"`
	TaskID        string                 `json:"task_id"`
	Status        string                 `json:"status"`
	Summary       string                 `json:"summary"`
	Outputs       map[string]interface{} `json:"outputs"`
	Artifacts     []interface{}          `json:"artifacts"`
}

func writeResultFile(path string, sessionID, taskID, status string, sessStatus SessionStatus) {
	if path == "" {
		return
	}
	result := resultFile{
		SchemaVersion: 1,
		SessionID:     sessionID,
		TaskID:        taskID,
		Status:        status,
		Summary:       sessStatus.Activity,
		Outputs:       map[string]interface{}{},
		Artifacts:     []interface{}{},
	}
	if sessStatus.Detail != "" {
		result.Outputs["detail"] = sessStatus.Detail
	}
	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return
	}
	tmpPath := path + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0600); err != nil {
		return
	}
	os.Rename(tmpPath, path)
}

func (r *ShellRunner) Status(ctx context.Context, sessionID string) (*SessionStatus, error) {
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

func (r *ShellRunner) Logs(ctx context.Context, sessionID string, follow bool) (io.ReadCloser, error) {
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
	if sess.logPath == "" {
		return nil, fmt.Errorf("no log file for session %q", sessionID)
	}
	f, err := os.Open(sess.logPath)
	if err != nil {
		return nil, fmt.Errorf("open log: %w", err)
	}
	return f, nil
}

func (r *ShellRunner) Cancel(ctx context.Context, sessionID string, signal string) error {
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
	if sess.cmd != nil && sess.cmd.Process != nil {
		sig := syscall.SIGTERM
		if signal == "SIGKILL" {
			sig = syscall.SIGKILL
		}
		return syscall.Kill(-sess.cmd.Process.Pid, sig)
	}
	return nil
}

func (r *ShellRunner) Attach(ctx context.Context, sessionID string) (TTYConn, error) {
	return nil, ErrTTYNotSupported
}

func (r *ShellRunner) Cleanup(ctx context.Context, sessionID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if sessionID == "" {
		return errors.New("session id is required")
	}
	sess, ok := r.sessions[sessionID]
	if ok && sess.tmpDir != "" {
		os.RemoveAll(sess.tmpDir)
	}
	delete(r.sessions, sessionID)
	removeSessionState(sessionID)
	return nil
}

func envMapToSlice(env map[string]string) []string {
	r := make([]string, 0, len(env))
	for k, v := range env {
		r = append(r, k+"="+v)
	}
	return r
}

// buildChildEnv constructs the environment slice for the child process.
// It inherits the request env (or the parent process env when reqEnv is nil)
// and injects AGENTS_RESULT_PATH so agents can write structured results to a
// runner-owned path outside the worktree.
func buildChildEnv(reqEnv map[string]string, resultPath string) []string {
	env := make(map[string]string, len(reqEnv)+1)
	if reqEnv != nil {
		for k, v := range reqEnv {
			env[k] = v
		}
	} else {
		for _, e := range os.Environ() {
			if k, v, ok := strings.Cut(e, "="); ok {
				env[k] = v
			}
		}
	}
	if resultPath != "" {
		env["AGENTS_RESULT_PATH"] = resultPath
	}
	return envMapToSlice(env)
}
