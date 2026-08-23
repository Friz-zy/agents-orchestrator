// Package tmux implements the local interactive runner. Tmux owns process
// lifetime; the stored session name is an opaque identity used for cancel,
// reconciliation, and local CLI attach after a supervisor restart.
package tmux

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

type Runner struct{ poll time.Duration }

var _ ports.Runner = (*Runner)(nil)
var _ ports.TerminalAttacher = (*Runner)(nil)
var _ ports.RunnerCompletion = (*Runner)(nil)

func New() *Runner                      { return &Runner{poll: 100 * time.Millisecond} }
func (*Runner) Type() domain.RunnerType { return domain.RunnerTypeTmux }

func (r *Runner) Run(ctx context.Context, req ports.RunRequest) (ports.RunResult, error) {
	if req.SessionID == "" || len(req.Argv) == 0 || req.Argv[0] == "" || req.Dir == "" || req.Timeout <= 0 {
		return ports.RunResult{}, fmt.Errorf("tmux runner: session, argv, directory, and positive timeout are required")
	}
	name := "agents_" + strings.ReplaceAll(string(req.SessionID), "-", "_")
	// A private tmux server inherits the child-only environment from this
	// process. This avoids placing secret values in tmux command arguments or
	// mutating another session's server environment.
	// Start an empty pane, set remain-on-exit, then respawn it with argv. This
	// avoids a fast child exiting before tmux has durable exit-status metadata.
	cmd := exec.Command("tmux", "-L", name, "new-session", "-d", "-s", name, "-c", req.Dir)
	cmd.Env = append([]string{"PATH=/usr/bin:/bin", "LANG=C", "LC_ALL=C"}, req.Environment...)
	if out, err := cmd.CombinedOutput(); err != nil {
		return ports.RunResult{}, fmt.Errorf("tmux runner: create session: %s", safeCommandError(out, err))
	}
	// Keep the completed pane available long enough to obtain its exit status.
	if err := exec.Command("tmux", "-L", name, "set-window-option", "-t", name, "remain-on-exit", "on").Run(); err != nil {
		_ = r.Cancel(context.Background(), domain.SessionRuntime{RunnerSession: name})
		return ports.RunResult{}, fmt.Errorf("tmux runner: set remain-on-exit")
	}
	pipeDone, cleanupPipe, err := r.pipeLogs(name, req.OnLog)
	if err != nil {
		_ = r.Cancel(context.Background(), domain.SessionRuntime{RunnerSession: name})
		return ports.RunResult{}, err
	}
	defer cleanupPipe()
	respawn := append([]string{"-L", name, "respawn-pane", "-k", "-t", name, "--"}, req.Argv...)
	respawnCmd := exec.Command("tmux", respawn...)
	respawnCmd.Env = cmd.Env
	if out, err := respawnCmd.CombinedOutput(); err != nil {
		_ = r.Cancel(context.Background(), domain.SessionRuntime{RunnerSession: name})
		return ports.RunResult{}, fmt.Errorf("tmux runner: respawn pane: %s", safeCommandError(out, err))
	}
	runtime := domain.SessionRuntime{RunnerSession: name, ProcessIdentity: "tmux:" + name, WorktreePath: req.Dir}
	if req.OnStarted != nil {
		if err := req.OnStarted(runtime); err != nil {
			_ = r.Cancel(context.Background(), runtime)
			return ports.RunResult{}, err
		}
	}
	deadline := time.NewTimer(req.Timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(r.poll)
	defer ticker.Stop()
	for {
		dead, status, exists := r.state(name)
		if !exists {
			return ports.RunResult{}, fmt.Errorf("tmux runner: session disappeared before completion")
		}
		if dead {
			_ = exec.Command("tmux", "-L", name, "pipe-pane", "-t", name).Run()
			_ = exec.Command("tmux", "-L", name, "kill-session", "-t", name).Run()
			if err := <-pipeDone; err != nil {
				_ = r.Cancel(context.Background(), runtime)
				return ports.RunResult{}, err
			}
			return ports.RunResult{ExitCode: status}, nil
		}
		select {
		case <-ctx.Done():
			if err := r.Cancel(context.Background(), runtime); err != nil {
				return ports.RunResult{}, fmt.Errorf("tmux runner: cancel: %w", err)
			}
			return ports.RunResult{Canceled: true}, nil
		case <-deadline.C:
			if err := r.Cancel(context.Background(), runtime); err != nil {
				return ports.RunResult{}, fmt.Errorf("tmux runner: timeout cancel: %w", err)
			}
			return ports.RunResult{TimedOut: true}, nil
		case <-ticker.C:
		}
	}
}

// pipeLogs uses a private FIFO rather than command-line environment injection
// or a durable raw log file. Tmux runs the fixed writer command; the Go reader
// sends bytes directly to the caller's redacting log callback. A PTY combines
// stdout/stderr, so Phase 3 labels this stream stdout; separate attribution
// requires a non-interactive side channel and is intentionally not invented.
func (r *Runner) pipeLogs(name string, onLog func(string, []byte) error) (<-chan error, func(), error) {
	dir, err := os.MkdirTemp("", "agents-tmux-")
	if err != nil {
		return nil, nil, fmt.Errorf("tmux runner: create log pipe: %w", err)
	}
	path := filepath.Join(dir, "stdout")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		os.RemoveAll(dir)
		return nil, nil, fmt.Errorf("tmux runner: create log fifo: %w", err)
	}
	done := make(chan error, 1)
	go func() {
		f, err := os.Open(path)
		if err != nil {
			done <- err
			return
		}
		defer f.Close()
		buf := make([]byte, 32*1024)
		for {
			n, readErr := f.Read(buf)
			if n > 0 && onLog != nil {
				if err := onLog("stdout", buf[:n]); err != nil {
					done <- err
					return
				}
			}
			if readErr != nil {
				if readErr == io.EOF {
					done <- nil
				} else {
					done <- readErr
				}
				return
			}
		}
	}()
	command := "cat > " + shellQuote(path)
	if err := exec.Command("tmux", "-L", name, "pipe-pane", "-o", "-t", name, command).Run(); err != nil {
		os.RemoveAll(dir)
		return nil, nil, fmt.Errorf("tmux runner: configure log pipe")
	}
	return done, func() { _ = os.RemoveAll(dir) }, nil
}

func shellQuote(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'" }

func (r *Runner) Cancel(ctx context.Context, runtime domain.SessionRuntime) error {
	if runtime.RunnerSession == "" {
		return fmt.Errorf("tmux runner: missing session identity")
	}
	if out, err := exec.CommandContext(ctx, "tmux", "-L", runtime.RunnerSession, "kill-session", "-t", runtime.RunnerSession).CombinedOutput(); err != nil {
		// A vanished private server is the only idempotent cancellation case.
		if !r.sessionExists(runtime.RunnerSession) {
			return nil
		}
		return fmt.Errorf("tmux runner: kill session: %s", safeCommandError(out, err))
	}
	return nil
}
func (r *Runner) IsRunning(runtime domain.SessionRuntime) bool {
	dead, _, exists := r.state(runtime.RunnerSession)
	return exists && !dead && runtime.RunnerSession != ""
}

// Completed exposes the retained pane's terminal exit status for bootstrap
// reconciliation. A dead pane is deliberately kept until this result has been
// consumed, preventing a short-lived tmux command from becoming an ambiguous
// "session disappeared" failure after the starting CLI exits.
func (r *Runner) Completed(runtime domain.SessionRuntime) (ports.RunResult, bool) {
	dead, status, exists := r.state(runtime.RunnerSession)
	if !exists || !dead || runtime.RunnerSession == "" {
		return ports.RunResult{}, false
	}
	return ports.RunResult{ExitCode: status}, true
}
func (r *Runner) Attach(ctx context.Context, runtime domain.SessionRuntime) error {
	if runtime.RunnerSession == "" || !r.IsRunning(runtime) {
		return fmt.Errorf("tmux runner: session is not running")
	}
	cmd := exec.CommandContext(ctx, "tmux", "-L", runtime.RunnerSession, "attach-session", "-t", runtime.RunnerSession)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

func (r *Runner) state(name string) (bool, int, bool) {
	if name == "" {
		return false, 0, false
	}
	out, err := exec.Command("tmux", "-L", name, "display-message", "-p", "-t", name, "#{pane_dead}:#{pane_dead_status}").Output()
	if err != nil {
		return false, 0, false
	}
	parts := strings.Split(strings.TrimSpace(string(out)), ":")
	if len(parts) != 2 {
		return false, 0, false
	}
	status := 0
	fmt.Sscan(parts[1], &status)
	return parts[0] == "1", status, true
}
func (r *Runner) sessionExists(name string) bool {
	return name != "" && exec.Command("tmux", "-L", name, "has-session", "-t", name).Run() == nil
}
func safeCommandError(out []byte, err error) string {
	if len(out) == 0 {
		return err.Error()
	}
	return strings.TrimSpace(string(out))
}
