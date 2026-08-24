// Package container implements the container runner (ADR-016): sessions
// execute inside a docker/podman container driven through the engine CLI as
// an external process — the same trust pattern as the tmux, git and agentapi
// integrations. No container SDK dependency is introduced; supply-chain
// review therefore reduces to the operator's pinned image reference.
//
// Security posture (v1):
//   - exactly ONE host directory is bind-mounted read-write: the session
//     worktree (isolated mode) or the resource directory (current mode);
//   - environment values, including vault-resolved secrets, reach the
//     container exclusively via a 0600 --env-file that never enters argv and
//     is removed as soon as the client has started the container;
//   - cancellation stops the container by its recorded name; restart
//     reconciliation uses `inspect` so an orchestrator crash mid-run
//     classifies the surviving container correctly.
package container

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/rzv/agents-orchestrator/internal/adapters/internal/procutil"
	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

// DefaultMountTarget is the in-container path where the session directory is
// mounted when no explicit target is configured.
const DefaultMountTarget = "/workspace"

// stopGraceSeconds bounds `stop` before the engine falls back to SIGKILL.
const stopGraceSeconds = "10"

type Runner struct {
	binary      string
	image       string
	mountTarget string
}

var _ ports.Runner = (*Runner)(nil)

// New validates the engine binary name and image reference.
func New(binary, image, mountTarget string) (*Runner, error) {
	binary = strings.TrimSpace(binary)
	if binary == "" {
		binary = "docker"
	}
	if binary != "docker" && binary != "podman" {
		return nil, fmt.Errorf("container runner: binary must be docker or podman, got %q", binary)
	}
	image = strings.TrimSpace(image)
	if !validImageReference(image) {
		return nil, fmt.Errorf("container runner: invalid image reference %q", image)
	}
	if strings.TrimSpace(mountTarget) == "" {
		mountTarget = DefaultMountTarget
	}
	if !filepath.IsAbs(mountTarget) || filepath.Clean(mountTarget) != mountTarget || strings.Contains(mountTarget, "..") {
		return nil, fmt.Errorf("container runner: mount target must be a clean absolute path")
	}
	return &Runner{binary: binary, image: image, mountTarget: mountTarget}, nil
}

func (r *Runner) Type() domain.RunnerType { return domain.RunnerTypeContainer }

// validImageReference accepts common registry/repository/tag/digest shapes:
// letters, digits and . : / _ - @ only.
func validImageReference(image string) bool {
	if image == "" || len(image) > 512 {
		return false
	}
	for _, c := range image {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '.' || c == ':' || c == '/' || c == '_' || c == '-' || c == '@':
		default:
			return false
		}
	}
	return true
}

func validSessionID(id domain.ID) bool {
	s := string(id)
	if s == "" || s == "." || s == ".." || filepath.Base(s) != s {
		return false
	}
	for _, c := range s {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '_', c == '-':
		default:
			return false
		}
	}
	return true
}

// Run executes req.Argv inside a fresh container attached to the current
// process streams. The engine client runs in its own process group; its exit
// code equals the container's entrypoint exit code.
func (r *Runner) Run(ctx context.Context, req ports.RunRequest) (ports.RunResult, error) {
	if len(req.Argv) == 0 || req.Argv[0] == "" {
		return ports.RunResult{}, fmt.Errorf("container runner: argv is required")
	}
	if req.Dir == "" || !filepath.IsAbs(req.Dir) {
		return ports.RunResult{}, fmt.Errorf("container runner: absolute working directory is required")
	}
	if info, err := os.Stat(req.Dir); err != nil || !info.IsDir() {
		return ports.RunResult{}, fmt.Errorf("container runner: working directory is not an existing directory")
	}
	if req.Timeout <= 0 {
		return ports.RunResult{}, fmt.Errorf("container runner: timeout must be positive")
	}
	if !validSessionID(req.SessionID) {
		return ports.RunResult{}, fmt.Errorf("container runner: invalid session id for container name")
	}
	containerName := "agents-" + string(req.SessionID)

	envFile, err := r.writeEnvFile(req.Environment)
	if err != nil {
		return ports.RunResult{}, err
	}

	runCtx, cancel := context.WithTimeout(ctx, req.Timeout)
	defer cancel()

	argv := r.buildRunArgs(containerName, envFile, req.Dir, req.Argv)
	cmd := exec.Command(r.binary, argv...)
	cmd.Env = append([]string{"PATH=/usr/local/bin:/usr/bin:/bin"}, "DOCKER_CLI_HINTS=false")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = os.Remove(envFile)
		return ports.RunResult{}, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = os.Remove(envFile)
		return ports.RunResult{}, err
	}
	if err := cmd.Start(); err != nil {
		_ = os.Remove(envFile)
		return ports.RunResult{}, fmt.Errorf("container runner: start %s: %w", r.binary, err)
	}
	// The client has read the env file by the time the container is created;
	// keep it only until start settles, then remove it regardless of outcome.
	defer os.Remove(envFile)

	clientPID := cmd.Process.Pid
	identity, identityErr := procutil.Identity(clientPID)
	runtime := domain.SessionRuntime{PID: clientPID, ProcessGroup: clientPID,
		ProcessIdentity: identity, WorktreePath: req.Dir, RunnerSession: containerName}
	if req.OnStarted != nil {
		if err := req.OnStarted(runtime); err != nil {
			_ = syscall.Kill(-clientPID, syscall.SIGKILL)
			_, _ = cmd.Process.Wait()
			_, _ = r.stopByName(context.Background(), containerName)
			return ports.RunResult{}, err
		}
	}
	if identityErr != nil {
		// Without a durable client identity reconciliation degrades to the
		// container-name probe; surface the launch anyway but remember it.
		runtime.ProcessIdentity = ""
	}

	var readers sync.WaitGroup
	var logErr error
	var logMu sync.Mutex
	consume := func(stream string, pipe interface{ Read([]byte) (int, error) }) {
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
	case <-runCtx.Done():
		timedOut = errors.Is(runCtx.Err(), context.DeadlineExceeded)
		canceled = !timedOut
		_, _ = r.stopByName(context.Background(), containerName)
		_ = syscall.Kill(-clientPID, syscall.SIGTERM)
		<-readDone
	}
	err = cmd.Wait()
	logMu.Lock()
	le := logErr
	logMu.Unlock()
	if le != nil {
		return ports.RunResult{}, fmt.Errorf("container runner: log sink: %w", le)
	}
	result := ports.RunResult{TimedOut: timedOut, Canceled: canceled}
	if err == nil {
		return result, nil
	}
	var exit interface{ ExitCode() int }
	if errors.As(err, &exit) {
		result.ExitCode = exit.ExitCode()
		return result, nil
	}
	// A killed client after a successful stop is the normal cancel path.
	if canceled || timedOut {
		return result, nil
	}
	return result, fmt.Errorf("container runner: wait: %w", err)
}

// buildRunArgs composes the engine invocation. Extracted for deterministic
// unit testing of the security-relevant flag set.
func (r *Runner) buildRunArgs(name, envFile, hostDir string, argv []string) []string {
	args := make([]string, 0, len(argv)+12)
	args = append(args,
		"run", "--rm",
		"--name", name,
		"--env-file", envFile,
		"--workdir", r.mountTarget,
		"-v", hostDir+":"+r.mountTarget,
		r.image,
	)
	return append(args, argv...)
}

// writeEnvFile materializes KEY=VALUE pairs into a 0600 file consumed by the
// engine client at startup. Values never enter argv or logs.
func (r *Runner) writeEnvFile(pairs []string) (string, error) {
	f, err := os.CreateTemp("", "agents-env-*.env")
	if err != nil {
		return "", fmt.Errorf("container runner: env file: %w", err)
	}
	path := f.Name()
	for _, pair := range pairs {
		if idx := strings.IndexByte(pair, '='); idx < 1 {
			_ = f.Close()
			_ = os.Remove(path)
			return "", fmt.Errorf("container runner: invalid environment pair")
		}
		if _, err := f.WriteString(pair + "\n"); err != nil {
			_ = f.Close()
			_ = os.Remove(path)
			return "", fmt.Errorf("container runner: env file write: %w", err)
		}
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}

// Cancel stops the container recorded in the runtime handle. The attached
// engine client exits once the container stops.
func (r *Runner) Cancel(ctx context.Context, runtime domain.SessionRuntime) error {
	if runtime.RunnerSession == "" {
		return fmt.Errorf("container runner: no container recorded in runtime")
	}
	stopped, err := r.stopByName(ctx, runtime.RunnerSession)
	if err != nil {
		return fmt.Errorf("container runner: stop: %w", err)
	}
	if stopped && runtime.ProcessGroup > 0 && r.clientAlive(runtime) {
		_ = syscall.Kill(-runtime.ProcessGroup, syscall.SIGTERM)
	}
	return nil
}

func (r *Runner) clientAlive(runtime domain.SessionRuntime) bool {
	if runtime.PID <= 0 || runtime.ProcessIdentity == "" {
		return false
	}
	identity, err := procutil.Identity(runtime.PID)
	return err == nil && identity == runtime.ProcessIdentity
}

// stopByName stops the named container. A missing container counts as
// already-stopped and returns (false, nil).
func (r *Runner) stopByName(ctx context.Context, name string) (bool, error) {
	stopCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(stopCtx, r.binary, "stop", "--time", stopGraceSeconds, name).CombinedOutput()
	if err != nil {
		if strings.Contains(strings.ToLower(string(out)), "no such container") {
			return false, nil
		}
		return false, fmt.Errorf("%s: %s", strings.TrimSpace(string(out)), err)
	}
	return true, nil
}

// IsRunning probes the engine for the container's running state. It does not
// depend on our client process being alive, so an orchestrator crash followed
// by restart still reconciles the surviving container correctly.
func (r *Runner) IsRunning(runtime domain.SessionRuntime) bool {
	if runtime.RunnerSession == "" {
		return false
	}
	out, err := exec.Command(r.binary, "inspect", "-f", "{{.State.Running}}", runtime.RunnerSession).Output()
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(out)) == "true"
}
