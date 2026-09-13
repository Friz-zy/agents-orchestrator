// Package container implements the container runner (ADR-016): sessions
// execute inside a docker/podman container driven through the engine CLI as
// an external process — the same trust pattern as the tmux, git and agentapi
// integrations. No container SDK dependency is introduced; supply-chain
// review therefore reduces to the operator's pinned image reference.
//
// Security posture (v1):
//   - exactly ONE host directory is bind-mounted read-write: the session
//     worktree (isolated mode) or the resource directory (current mode);
//     the operator-owned agent config is a separate read-only bind and nested
//     Podman storage is a fixed named volume;
//   - environment values, including vault-resolved secrets, reach the
//     container exclusively via a 0600 --env-file that never enters argv and
//     is removed as soon as the client has started the container;
//   - cancellation stops the container by its recorded name; restart
//     reconciliation uses `inspect` so an orchestrator crash mid-run
//     classifies the surviving container correctly;
//   - helper containers receive read-only rootfs, no-new-privileges, dropped
//     capabilities, bridge networking and bounded resources by default. This
//     is an auxiliary runtime contract, not a VM-grade jail.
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

const (
	DefaultConfigTarget  = "/sandbox/config"
	DefaultStorageTarget = "/home/podman/.local/share/containers"
	DefaultStorageVolume = "podman-storage"
	DefaultNetworkMode   = "bridge"
	DefaultDockerUserNS  = "host"
	DefaultPodmanUserNS  = "keep-id"
	DefaultAgentAPIPort  = 3284
)

// stopGraceSeconds bounds `stop` before the engine falls back to SIGKILL.
const stopGraceSeconds = "10"

const maxRuntime = 24 * time.Hour

type Runner struct {
	binary           string
	image            string
	mountTarget      string
	configDir        string
	storageVolume    string
	networkMode      string
	userNSMode       string
	agentAPIPort     int
	agentAPIHostPort int
}

// RuntimeOptions are the typed, allowlisted container settings. There is
// intentionally no raw engine-argument escape hatch: every engine flag is
// composed by buildRunArgs from this contract.
type RuntimeOptions struct {
	ConfigDir        string
	StorageVolume    string
	NetworkMode      string
	AllowHostNetwork bool
	UserNSMode       string
	AgentAPIPort     int
	AgentAPIHostPort int
}

var _ ports.Runner = (*Runner)(nil)

// New validates the engine binary name, image reference and typed runtime
// contract. The variadic form preserves the small legacy constructor for
// callers that use the fixed defaults.
func New(binary, image, mountTarget string, options ...RuntimeOptions) (*Runner, error) {
	binary = strings.TrimSpace(binary)
	if binary == "" {
		binary = "docker"
	}
	if binary != "docker" && binary != "podman" {
		return nil, fmt.Errorf("container runner: binary must be docker or podman, got %q", binary)
	}
	image = strings.TrimSpace(image)
	if !validImageReference(image) {
		return nil, fmt.Errorf("container runner: image reference must be digest pinned: %q", image)
	}
	if strings.TrimSpace(mountTarget) == "" {
		mountTarget = DefaultMountTarget
	}
	if mountTarget != DefaultMountTarget {
		return nil, fmt.Errorf("container runner: mount target %q is not in the allowlist; use %s", mountTarget, DefaultMountTarget)
	}
	if len(options) > 1 {
		return nil, fmt.Errorf("container runner: at most one runtime options value is supported")
	}
	var opts RuntimeOptions
	if len(options) == 1 {
		opts = options[0]
	}
	configDir := strings.TrimSpace(opts.ConfigDir)
	if configDir != "" && (!filepath.IsAbs(configDir) || filepath.Clean(configDir) != configDir || strings.Contains(configDir, "..") || strings.ContainsRune(configDir, '\x00')) {
		return nil, fmt.Errorf("container runner: config directory must be a clean absolute host path")
	}
	storageVolume := strings.TrimSpace(opts.StorageVolume)
	if storageVolume == "" {
		storageVolume = DefaultStorageVolume
	}
	if storageVolume != DefaultStorageVolume {
		return nil, fmt.Errorf("container runner: storage volume %q is not in the allowlist", storageVolume)
	}
	networkMode := strings.TrimSpace(opts.NetworkMode)
	if networkMode == "" {
		networkMode = DefaultNetworkMode
	}
	if networkMode != "bridge" && networkMode != "host" {
		return nil, fmt.Errorf("container runner: network mode must be bridge or host")
	}
	if networkMode == "host" && !opts.AllowHostNetwork {
		return nil, fmt.Errorf("container runner: host network requires explicit fallback approval")
	}
	userNSMode := strings.TrimSpace(opts.UserNSMode)
	if userNSMode == "" {
		if binary == "podman" {
			userNSMode = DefaultPodmanUserNS
		} else {
			userNSMode = DefaultDockerUserNS
		}
	}
	if userNSMode != "host" && userNSMode != "keep-id" {
		return nil, fmt.Errorf("container runner: userns mode must be host or keep-id")
	}
	if binary == "docker" && userNSMode == "keep-id" {
		return nil, fmt.Errorf("container runner: Docker does not support the Podman keep-id userns contract")
	}
	agentAPIPort := opts.AgentAPIPort
	if agentAPIPort == 0 {
		agentAPIPort = DefaultAgentAPIPort
	}
	hostPort := opts.AgentAPIHostPort
	if hostPort == 0 {
		hostPort = agentAPIPort
	}
	for label, port := range map[string]int{"AgentAPI port": agentAPIPort, "AgentAPI host port": hostPort} {
		if port < 1024 || port > 65535 {
			return nil, fmt.Errorf("container runner: %s %d is outside 1024-65535", label, port)
		}
	}
	if networkMode == "host" && hostPort != agentAPIPort {
		return nil, fmt.Errorf("container runner: host network AgentAPI host port %d must match container port %d", hostPort, agentAPIPort)
	}
	return &Runner{
		binary: binary, image: image, mountTarget: mountTarget,
		configDir: configDir, storageVolume: storageVolume,
		networkMode: networkMode, userNSMode: userNSMode,
		agentAPIPort: agentAPIPort, agentAPIHostPort: hostPort,
	}, nil
}

func (r *Runner) Type() domain.RunnerType { return domain.RunnerTypeContainer }

// Image returns the immutable image reference selected for this runner. It is
// exposed for composition/audit tests without exposing command construction.
func (r *Runner) Image() string { return r.image }

// NetworkMode reports the effective engine mode used by buildRunArgs, not the
// requested mode before defaults are applied.
func (r *Runner) NetworkMode() string { return r.networkMode }

// UserNSMode reports the engine-specific user namespace behavior.
func (r *Runner) UserNSMode() string { return r.userNSMode }

func (r *Runner) AgentAPIPort() int     { return r.agentAPIPort }
func (r *Runner) AgentAPIHostPort() int { return r.agentAPIHostPort }

// validImageReference accepts only immutable OCI image references. A tag may
// accompany the digest for operator readability, but the digest is the
// execution identity and the mutable latest alias is never accepted.
func validImageReference(image string) bool {
	if image == "" || len(image) > 512 || strings.HasPrefix(image, "/") || strings.HasPrefix(image, ".") || strings.Contains(image, "..") || strings.Contains(image, ":latest") {
		return false
	}
	digestAt := strings.LastIndex(image, "@sha256:")
	if digestAt <= 0 || strings.Count(image, "@") != 1 || len(image)-digestAt-len("@sha256:") != 64 {
		return false
	}
	for _, c := range image[digestAt+len("@sha256:"):] {
		if !((c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') || (c >= '0' && c <= '9')) {
			return false
		}
	}
	for _, c := range image[:digestAt] {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '.' || c == ':' || c == '/' || c == '_' || c == '-':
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

// managedDescriptorPath is the spelling returned by the worktree provisioner
// while it retains an O_NOFOLLOW directory descriptor. The descriptor path is
// intentionally accepted only for the current process; ordinary caller paths
// must remain symlink-free.
func managedDescriptorPath(path string) bool {
	prefix := filepath.Join("/proc", fmt.Sprint(os.Getpid()), "fd") + string(filepath.Separator)
	if !strings.HasPrefix(path, prefix) {
		return false
	}
	rel := strings.TrimPrefix(path, prefix)
	parts := strings.Split(rel, string(filepath.Separator))
	if len(parts) < 2 || parts[0] == "" {
		return false
	}
	for _, c := range parts[0] {
		if c < '0' || c > '9' {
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
	for _, arg := range req.Argv {
		if strings.ContainsRune(arg, '\x00') {
			return ports.RunResult{}, fmt.Errorf("container runner: argv contains NUL")
		}
	}
	if req.Dir == "" || !filepath.IsAbs(req.Dir) {
		return ports.RunResult{}, fmt.Errorf("container runner: absolute working directory is required")
	}
	if filepath.Clean(req.Dir) != req.Dir {
		return ports.RunResult{}, fmt.Errorf("container runner: working directory must be canonical")
	}
	if info, err := os.Lstat(req.Dir); err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return ports.RunResult{}, fmt.Errorf("container runner: working directory is not an existing directory")
	}
	if physical, err := filepath.EvalSymlinks(req.Dir); err != nil || (filepath.Clean(physical) != req.Dir && !managedDescriptorPath(req.Dir)) {
		return ports.RunResult{}, fmt.Errorf("container runner: working directory must not contain symlinks")
	}
	if r.configDir != "" {
		if err := validateMountDirectory(r.configDir); err != nil {
			return ports.RunResult{}, fmt.Errorf("container runner: config mount: %w", err)
		}
	}
	if req.Timeout <= 0 {
		return ports.RunResult{}, fmt.Errorf("container runner: timeout must be positive")
	}
	if req.Timeout > maxRuntime {
		return ports.RunResult{}, fmt.Errorf("container runner: timeout must not exceed 24h")
	}
	if !validSessionID(req.SessionID) {
		return ports.RunResult{}, fmt.Errorf("container runner: invalid session id for container name")
	}
	containerName := "agents-" + string(req.SessionID)

	env, err := r.environmentPairs(req.Environment)
	if err != nil {
		return ports.RunResult{}, err
	}
	envFile, err := r.writeEnvFile(env)
	if err != nil {
		return ports.RunResult{}, err
	}

	runCtx, cancel := context.WithTimeout(ctx, req.Timeout)
	defer cancel()

	argv := r.buildRunArgs(containerName, envFile, req.Dir, req.Argv)
	cmd := r.engineCommand(runCtx, argv...)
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
	args := make([]string, 0, len(argv)+48)
	args = append(args,
		"run", "--rm", "--init", "--read-only", "--cap-drop=ALL",
		"--security-opt", "no-new-privileges:true",
		"--network", r.networkMode,
		"--user", "1000:1000", "--userns", r.userNSMode,
	)
	if r.networkMode == "bridge" {
		args = append(args, "--publish", fmt.Sprintf("127.0.0.1:%d:%d", r.agentAPIHostPort, r.agentAPIPort))
	}
	args = append(args,
		"--pids-limit", "512",
		"--memory", "4g",
		"--cpus", "2",
		"--shm-size", "64m",
		"--ulimit", "nofile=4096:4096",
		"--tmpfs", "/tmp:rw,nosuid,nodev,noexec,size=512m,mode=1777",
		"--tmpfs", "/run/user/1000:rw,nosuid,nodev,noexec,size=64m,mode=0700",
		"--mount", "type=volume,source="+r.storageVolume+",target="+DefaultStorageTarget,
		"--name", name,
		"--env-file", envFile,
		"--workdir", r.mountTarget,
		"--mount", "type=bind,source="+hostDir+",target="+r.mountTarget,
	)
	if r.configDir != "" {
		args = append(args, "--mount", "type=bind,source="+r.configDir+",target="+DefaultConfigTarget+",readonly")
	}
	args = append(args,
		r.image,
	)
	return append(args, argv...)
}

func validateMountDirectory(path string) error {
	if path == "" || !filepath.IsAbs(path) || filepath.Clean(path) != path || strings.Contains(path, "..") || strings.ContainsRune(path, '\x00') {
		return fmt.Errorf("source must be a clean absolute path")
	}
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("source must be an existing non-symlink directory")
	}
	physical, err := filepath.EvalSymlinks(path)
	if err != nil || filepath.Clean(physical) != path {
		return fmt.Errorf("source must not contain symlink components")
	}
	return nil
}

var fixedEnvironmentNames = map[string]struct{}{
	"HOME": {}, "XDG_CONFIG_HOME": {}, "XDG_CACHE_HOME": {}, "XDG_DATA_HOME": {},
	"XDG_STATE_HOME": {}, "XDG_RUNTIME_DIR": {}, "AGENTAPI_PORT": {}, "AGENTAPI_HOST_PORT": {},
	"AGENTAPI_ALLOWED_HOSTS": {}, "AGENTAPI_ALLOWED_ORIGINS": {}, "AGENT_CONFIG_DIR": {},
	"SANDBOX_RUNTIME": {}, "SANDBOX_SETUP_HOOK": {}, "SANDBOX_ALLOW_NON_GIT": {},
	"SANDBOX_PROTOCOL": {}, "SANDBOX_NETWORK_MODE": {}, "SANDBOX_ALLOW_HOST_NETWORK": {},
	"SANDBOX_AGENT_ALLOWLIST": {}, "SANDBOX_CLI_ALLOWLIST": {}, "SANDBOX_WORKSPACE": {},
	"SANDBOX_MAX_RUNTIME_SECONDS": {}, "SANDBOX_READY_TIMEOUT_SECONDS": {},
	"SANDBOX_WORKSPACE_MAX_BYTES": {}, "SANDBOX_STORAGE_MAX_BYTES": {},
	"SANDBOX_FILE_SIZE_LIMIT_BYTES": {}, "CONTAINERS_RUNROOT": {},
	"CONTAINERS_GRAPHROOT": {},
}

func validEnvironmentName(name string) bool {
	if name == "" {
		return false
	}
	for i, c := range name {
		if c == '_' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || i > 0 && c >= '0' && c <= '9' {
			continue
		}
		return false
	}
	return true
}

func (r *Runner) environmentPairs(user []string) ([]string, error) {
	pairs := []string{
		"HOME=/home/podman",
		"XDG_CONFIG_HOME=" + DefaultConfigTarget,
		"XDG_CACHE_HOME=/tmp/agent-cache",
		"XDG_DATA_HOME=/tmp/agent-data",
		"XDG_STATE_HOME=/tmp/agent-state",
		"XDG_RUNTIME_DIR=/tmp/agent-runtime",
		fmt.Sprintf("AGENTAPI_PORT=%d", r.agentAPIPort),
		fmt.Sprintf("AGENTAPI_HOST_PORT=%d", r.agentAPIHostPort),
		"AGENTAPI_ALLOWED_HOSTS=localhost,127.0.0.1,[::1]",
		fmt.Sprintf("AGENTAPI_ALLOWED_ORIGINS=http://localhost:%d,http://127.0.0.1:%d", r.agentAPIHostPort, r.agentAPIHostPort),
		"AGENT_CONFIG_DIR=" + DefaultConfigTarget,
		"SANDBOX_RUNTIME=1",
		"SANDBOX_SETUP_HOOK=worktree-first",
		"SANDBOX_ALLOW_NON_GIT=1",
		"SANDBOX_PROTOCOL=coder-agentapi",
		"SANDBOX_NETWORK_MODE=" + r.networkMode,
	}
	if r.networkMode == "host" {
		pairs = append(pairs, "SANDBOX_ALLOW_HOST_NETWORK=1")
	}
	seen := make(map[string]struct{}, len(pairs)+len(user))
	for _, pair := range pairs {
		name, err := environmentPairName(pair)
		if err != nil {
			return nil, err
		}
		seen[name] = struct{}{}
	}
	for _, pair := range user {
		name, err := environmentPairName(pair)
		if err != nil {
			return nil, err
		}
		if _, reserved := fixedEnvironmentNames[name]; reserved {
			return nil, fmt.Errorf("container runner: environment name %q is reserved by the sandbox contract", name)
		}
		if _, duplicate := seen[name]; duplicate {
			return nil, fmt.Errorf("container runner: duplicate environment name %q", name)
		}
		seen[name] = struct{}{}
		pairs = append(pairs, pair)
	}
	return pairs, nil
}

func environmentPairName(pair string) (string, error) {
	if strings.ContainsAny(pair, "\x00\r\n") {
		return "", fmt.Errorf("container runner: environment pair contains a control character")
	}
	idx := strings.IndexByte(pair, '=')
	if idx < 1 || !validEnvironmentName(pair[:idx]) {
		return "", fmt.Errorf("container runner: invalid environment pair")
	}
	return pair[:idx], nil
}

// writeEnvFile materializes KEY=VALUE pairs into a 0600 file consumed by the
// engine client at startup. Values never enter argv or logs.
func (r *Runner) writeEnvFile(pairs []string) (string, error) {
	f, err := os.CreateTemp("", "agents-env-*.env")
	if err != nil {
		return "", fmt.Errorf("container runner: env file: %w", err)
	}
	path := f.Name()
	seen := make(map[string]struct{}, len(pairs))
	for _, pair := range pairs {
		name, err := environmentPairName(pair)
		if err != nil {
			_ = f.Close()
			_ = os.Remove(path)
			return "", err
		}
		if _, ok := seen[name]; ok {
			_ = f.Close()
			_ = os.Remove(path)
			return "", fmt.Errorf("container runner: duplicate environment name %q", name)
		}
		seen[name] = struct{}{}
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

// engineCommand deliberately starts with a minimal environment for every
// engine operation, including stop/inspect reconciliation. Otherwise a host
// DOCKER_HOST or CONTAINER_HOST could redirect a lifecycle action to an
// operator-selected socket outside this runner's contract.
func (r *Runner) engineCommand(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, r.binary, args...)
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "DOCKER_CLI_HINTS=false"}
	return cmd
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
	out, err := r.engineCommand(stopCtx, "stop", "--time", stopGraceSeconds, name).CombinedOutput()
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
	out, err := r.engineCommand(context.Background(), "inspect", "-f", "{{.State.Running}}", runtime.RunnerSession).Output()
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(out)) == "true"
}
