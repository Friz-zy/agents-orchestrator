// Package shell implements the local argv-only runner.
package shell

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

type Runner struct{ cancelGrace time.Duration }

var _ ports.Runner = (*Runner)(nil)

func New() *Runner                        { return &Runner{cancelGrace: 3 * time.Second} }
func (r *Runner) Type() domain.RunnerType { return domain.RunnerTypeShell }

func (r *Runner) Run(ctx context.Context, req ports.RunRequest) (ports.RunResult, error) {
	if len(req.Argv) == 0 || req.Argv[0] == "" {
		return ports.RunResult{}, fmt.Errorf("shell runner: argv is required")
	}
	if req.Dir == "" {
		return ports.RunResult{}, fmt.Errorf("shell runner: working directory is required")
	}
	if req.Timeout <= 0 {
		return ports.RunResult{}, fmt.Errorf("shell runner: timeout must be positive")
	}
	runCtx, cancel := context.WithTimeout(ctx, req.Timeout)
	defer cancel()
	cmd := exec.Command(req.Argv[0], req.Argv[1:]...)
	cmd.Dir = req.Dir
	cmd.Env = append([]string{"PATH=/usr/bin:/bin", "LANG=C", "LC_ALL=C"}, req.Environment...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return ports.RunResult{}, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return ports.RunResult{}, err
	}
	if err := cmd.Start(); err != nil {
		return ports.RunResult{}, fmt.Errorf("shell runner: start: %w", err)
	}
	identity, err := processIdentity(cmd.Process.Pid)
	if err != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Wait()
		return ports.RunResult{}, fmt.Errorf("shell runner: process identity: %w", err)
	}
	runtime := domain.SessionRuntime{PID: cmd.Process.Pid, ProcessGroup: cmd.Process.Pid, ProcessIdentity: identity, WorktreePath: req.Dir}
	if req.OnStarted != nil {
		if err := req.OnStarted(runtime); err != nil {
			_ = r.Cancel(context.Background(), runtime)
			_ = cmd.Wait()
			return ports.RunResult{}, err
		}
	}
	var readers sync.WaitGroup
	var logErr error
	var logMu sync.Mutex
	consume := func(stream string, pipe io.Reader) {
		defer readers.Done()
		buf := make([]byte, 32*1024)
		for {
			n, e := pipe.Read(buf)
			if n > 0 && req.OnLog != nil {
				if err := req.OnLog(stream, buf[:n]); err != nil {
					logMu.Lock()
					if logErr == nil {
						logErr = err
					}
					logMu.Unlock()
				}
			}
			if e != nil {
				return
			}
		}
	}
	readers.Add(2)
	go consume("stdout", stdout)
	go consume("stderr", stderr)
	readDone := make(chan struct{})
	go func() { readers.Wait(); close(readDone) }()
	timedOut := false
	canceled := false
	select {
	case <-readDone:
		// Child-owned stdout/stderr descriptors closed naturally. Calling Wait
		// only now prevents it from closing pipes before short-lived children
		// have been drained by the streaming collectors.
	case <-runCtx.Done():
		timedOut = errors.Is(runCtx.Err(), context.DeadlineExceeded)
		canceled = !timedOut
		_ = r.Cancel(context.Background(), runtime)
		<-readDone
	}
	err = cmd.Wait()
	logMu.Lock()
	le := logErr
	logMu.Unlock()
	if le != nil {
		return ports.RunResult{}, fmt.Errorf("shell runner: log sink: %w", le)
	}
	result := ports.RunResult{TimedOut: timedOut, Canceled: canceled}
	if err == nil {
		return result, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		result.ExitCode = exit.ExitCode()
		if timedOut || canceled {
			return result, nil
		}
		return result, nil
	}
	return result, fmt.Errorf("shell runner: wait: %w", err)
}

// Cancel sends TERM then KILL to the process group. A negative PID is required
// by POSIX to avoid leaving children of the runner process alive.
func (r *Runner) Cancel(ctx context.Context, runtime domain.SessionRuntime) error {
	if runtime.ProcessGroup <= 0 {
		return fmt.Errorf("shell runner: invalid process group")
	}
	if !r.IsRunning(runtime) {
		// A vanished process is already stopped. An identity mismatch must never
		// signal a recycled PID/process group owned by an unrelated process.
		return nil
	}
	if err := syscall.Kill(-runtime.ProcessGroup, syscall.SIGTERM); err != nil && err != syscall.ESRCH {
		return fmt.Errorf("shell runner: terminate group: %w", err)
	}
	timer := time.NewTimer(r.cancelGrace)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
		if err := syscall.Kill(-runtime.ProcessGroup, syscall.SIGKILL); err != nil && err != syscall.ESRCH {
			return fmt.Errorf("shell runner: kill group: %w", err)
		}
	}
	return nil
}
func (r *Runner) IsRunning(runtime domain.SessionRuntime) bool {
	if runtime.PID <= 0 || runtime.ProcessIdentity == "" {
		return false
	}
	identity, err := processIdentity(runtime.PID)
	return err == nil && identity == runtime.ProcessIdentity
}

// processIdentity uses Linux's immutable per-process start time. The identity
// is recorded at spawn and prevents a later PID reuse from being reconciled or
// signalled as though it were the original process.
func processIdentity(pid int) (string, error) {
	if pid <= 0 {
		return "", fmt.Errorf("invalid pid")
	}
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return "", err
	}
	end := strings.LastIndexByte(string(b), ')')
	if end < 0 {
		return "", fmt.Errorf("invalid proc stat")
	}
	fields := strings.Fields(string(b)[end+1:])
	// Fields after comm begin at kernel field 3; starttime is field 22.
	if len(fields) <= 19 {
		return "", fmt.Errorf("incomplete proc stat")
	}
	return "linux-starttime:" + fields[19], nil
}
func Env(name, value string) (string, error) {
	if name == "" {
		return "", fmt.Errorf("shell runner: empty environment name")
	}
	for _, c := range name {
		if !(c == '_' || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')) {
			return "", fmt.Errorf("shell runner: invalid environment name")
		}
	}
	if value == "" {
		return name + "=", nil
	}
	return name + "=" + value, nil
}
func Zero(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
