package container

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

func TestNewValidation(t *testing.T) {
	for _, bad := range []struct{ binary, image string }{
		{"nerdctl", "alpine"},
		{"docker", "alpine;rm -rf"},
		{"docker", "../escape"},
		{"docker", "alpine:3.20"}, // mutable image identity is not allowed
		{"docker", ""},            // image is mandatory for the container runner
	} {
		if _, err := New(bad.binary, bad.image, ""); err == nil {
			t.Fatalf("New(%q,%q) accepted", bad.binary, bad.image)
		}
	}
	r, err := New("podman", "alpine:3.20@sha256:1111111111111111111111111111111111111111111111111111111111111111", "")
	if err != nil || r.Type() != domain.RunnerTypeContainer {
		t.Fatalf("New defaults: %v", err)
	}
}

func TestBuildRunArgsShape(t *testing.T) {
	r, err := New("docker", "alpine:3.20@sha256:abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789", "/workspace")
	if err != nil {
		t.Fatal(err)
	}
	args := r.buildRunArgs("agents-sess_x", "/tmp/env", "/host/dir", []string{"/bin/echo", "hi"})
	want := []string{"run", "--rm", "--init", "--read-only", "--cap-drop=ALL", "--security-opt", "no-new-privileges:true",
		"--network", "bridge", "--user", "1000:1000", "--userns", "host",
		"--publish", "127.0.0.1:3284:3284", "--pids-limit", "512", "--memory", "4g", "--cpus", "2",
		"--shm-size", "64m", "--ulimit", "nofile=4096:4096",
		"--tmpfs", "/tmp:rw,nosuid,nodev,noexec,size=512m,mode=1777",
		"--tmpfs", "/run/user/1000:rw,nosuid,nodev,noexec,size=64m,mode=0700",
		"--mount", "type=volume,source=podman-storage,target=/home/podman/.local/share/containers",
		"--name", "agents-sess_x", "--env-file", "/tmp/env",
		"--workdir", "/workspace", "--mount", "type=bind,source=/host/dir,target=/workspace", "alpine:3.20@sha256:abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789",
		"/bin/echo", "hi"}
	if len(args) != len(want) {
		t.Fatalf("args = %v", args)
	}
	for i := range want {
		if args[i] != want[i] {
			t.Fatalf("args[%d] = %q, want %q", i, args[i], want[i])
		}
	}
}

func TestBuildRunArgsRejectsHostNetworkPortPublication(t *testing.T) {
	r, err := New("podman", "alpine:3.20@sha256:1111111111111111111111111111111111111111111111111111111111111111", "", RuntimeOptions{NetworkMode: "host", AllowHostNetwork: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(r.buildRunArgs("agents-sess_x", "/tmp/env", "/host/dir", []string{"true"}), " "); strings.Contains(got, "--publish") {
		t.Fatalf("default argument shape unexpectedly contains a host-network fallback: %s", got)
	}
}

func TestHostNetworkRequiresMatchingAgentAPIPorts(t *testing.T) {
	image := "sandbox@sha256:1111111111111111111111111111111111111111111111111111111111111111"
	if _, err := New("podman", image, "", RuntimeOptions{
		NetworkMode:      "host",
		AllowHostNetwork: true,
		AgentAPIPort:     3284,
		AgentAPIHostPort: 43284,
	}); err == nil || !strings.Contains(err.Error(), "must match") {
		t.Fatalf("host port mismatch was accepted: %v", err)
	}
	if _, err := New("podman", image, "", RuntimeOptions{
		NetworkMode:      "host",
		AllowHostNetwork: true,
		AgentAPIPort:     3284,
		AgentAPIHostPort: 3284,
	}); err != nil {
		t.Fatalf("matching host ports were rejected: %v", err)
	}
}

func TestBuildRunArgsMatchesComposeMountAndAgentAPIPortContract(t *testing.T) {
	configDir := t.TempDir()
	r, err := New("docker", "sandbox@sha256:1111111111111111111111111111111111111111111111111111111111111111", "", RuntimeOptions{ConfigDir: configDir, AgentAPIPort: 3284, AgentAPIHostPort: 43284})
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Join(r.buildRunArgs("agents-sess_contract", "/tmp/env", "/host/workspace", []string{"opencode", "run"}), " ")
	for _, want := range []string{
		"type=bind,source=/host/workspace,target=/workspace",
		"type=bind,source=" + configDir + ",target=/sandbox/config,readonly",
		"type=volume,source=podman-storage,target=/home/podman/.local/share/containers",
		"127.0.0.1:43284:3284",
	} {
		if !strings.Contains(args, want) {
			t.Fatalf("engine args missing %q: %s", want, args)
		}
	}
}

func TestEnvironmentPairsProtectComposeContract(t *testing.T) {
	r, err := New("docker", "sandbox@sha256:1111111111111111111111111111111111111111111111111111111111111111", "")
	if err != nil {
		t.Fatal(err)
	}
	pairs, err := r.environmentPairs([]string{"LANG=C"})
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(pairs, "\n")
	for _, want := range []string{"AGENTAPI_PORT=3284", "AGENT_CONFIG_DIR=/sandbox/config", "SANDBOX_PROTOCOL=coder-agentapi", "SANDBOX_NETWORK_MODE=bridge"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("environment contract missing %q: %s", want, joined)
		}
	}
	if _, err := r.environmentPairs([]string{"AGENTAPI_PORT=9999"}); err == nil {
		t.Fatal("reserved AgentAPI environment override was accepted")
	}
}

func TestEnvironmentPairsProtectSandboxPolicyContract(t *testing.T) {
	r, err := New("docker", "sandbox@sha256:1111111111111111111111111111111111111111111111111111111111111111", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		"SANDBOX_AGENT_ALLOWLIST",
		"SANDBOX_CLI_ALLOWLIST",
		"SANDBOX_WORKSPACE",
		"SANDBOX_MAX_RUNTIME_SECONDS",
		"SANDBOX_READY_TIMEOUT_SECONDS",
		"SANDBOX_WORKSPACE_MAX_BYTES",
		"SANDBOX_STORAGE_MAX_BYTES",
		"SANDBOX_FILE_SIZE_LIMIT_BYTES",
		"CONTAINERS_RUNROOT",
		"CONTAINERS_GRAPHROOT",
	} {
		if _, err := r.environmentPairs([]string{name + "=override"}); err == nil {
			t.Fatalf("sandbox policy environment override %q was accepted", name)
		}
	}
}

func TestEnvironmentPairsPassHostNetworkApprovalOnlyForExplicitHostMode(t *testing.T) {
	bridge, err := New("docker", "sandbox@sha256:1111111111111111111111111111111111111111111111111111111111111111", "")
	if err != nil {
		t.Fatal(err)
	}
	bridgeEnv, err := bridge.environmentPairs(nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(bridgeEnv, "\n"), "SANDBOX_ALLOW_HOST_NETWORK=") {
		t.Fatalf("bridge mode passed host-network approval: %v", bridgeEnv)
	}

	host, err := New("podman", "sandbox@sha256:1111111111111111111111111111111111111111111111111111111111111111", "", RuntimeOptions{
		NetworkMode:      "host",
		AllowHostNetwork: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	hostEnv, err := host.environmentPairs(nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(hostEnv, "\n"), "SANDBOX_ALLOW_HOST_NETWORK=1") {
		t.Fatalf("host mode omitted explicit host-network approval: %v", hostEnv)
	}
}

func TestEngineCommandsUseMinimalEnvironment(t *testing.T) {
	r, err := New("docker", "sandbox@sha256:1111111111111111111111111111111111111111111111111111111111111111", "")
	if err != nil {
		t.Fatal(err)
	}
	env := strings.Join(r.engineCommand(context.Background(), "version").Env, "\n")
	for _, forbidden := range []string{"DOCKER_HOST=", "CONTAINER_HOST=", "SSH_AUTH_SOCK="} {
		if strings.Contains(env, forbidden) {
			t.Fatalf("engine environment inherited %q: %s", forbidden, env)
		}
	}
}

func TestRunRejectsNonCanonicalWorkingDirectoryBeforeEngineInvocation(t *testing.T) {
	r, err := New("docker", "alpine:3.20@sha256:1111111111111111111111111111111111111111111111111111111111111111", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"relative", "/tmp/../tmp", "/tmp/missing-agents-container-dir"} {
		if _, err := r.Run(context.Background(), ports.RunRequest{SessionID: "sess_path", Argv: []string{"true"}, Dir: dir, Timeout: time.Second}); err == nil {
			t.Fatalf("non-canonical/nonexistent dir %q accepted", dir)
		}
	}
}

func TestRunRejectsUnboundedTimeoutBeforeEngineInvocation(t *testing.T) {
	r, err := New("docker", "alpine:3.20@sha256:1111111111111111111111111111111111111111111111111111111111111111", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Run(context.Background(), ports.RunRequest{
		SessionID: "sess_timeout", Argv: []string{"true"}, Dir: t.TempDir(), Timeout: 25 * time.Hour,
	}); err == nil || !strings.Contains(err.Error(), "24h") {
		t.Fatalf("unbounded timeout was accepted: %v", err)
	}
}

func TestWriteEnvFilePermsAndContent(t *testing.T) {
	r := &Runner{}
	path, err := r.writeEnvFile([]string{"SECRET_TOKEN=vault-value", "LANG=C"})
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(path)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("env file perms = %o, want 600", perm)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "SECRET_TOKEN=vault-value\n") || !strings.Contains(string(b), "LANG=C\n") {
		t.Fatalf("env file content wrong:\n%s", b)
	}
	if _, err := r.writeEnvFile([]string{"novalue"}); err == nil {
		t.Fatal("pair without '=' accepted")
	}
}

// daemonAvailable reports whether a live engine is reachable.
func daemonAvailable(t *testing.T, binary string) bool {
	t.Helper()
	return exec.Command(binary, "info").Run() == nil
}

// canCreateContainers proves the environment may actually create containers.
// Nested/containerized CI sandboxes commonly forbid the proc mount even though
// info and pull succeed; those hosts skip the lifecycle tests rather than fail.
func canCreateContainers(t *testing.T, binary, image string) {
	t.Helper()
	out, err := exec.Command(binary, "run", "--rm", image, "/bin/true").CombinedOutput()
	if err != nil {
		t.Skipf("engine cannot create containers in this environment: %v: %s", err, strings.TrimSpace(string(out)))
	}
}

// TestRunCancelIsRunningAgainstRealDaemon exercises the full lifecycle on the
// local engine: attached run streams logs and propagates the exit code,
// cancellation stops the container by name, and inspect reflects state.
func TestRunCancelIsRunningAgainstRealDaemon(t *testing.T) {
	const image = "alpine:3.20@sha256:d9e853e87e55526f6b2917df91a2115c36dd7c696a35be12163d44e6e2a4b6bc"
	const binary = "docker"
	if !daemonAvailable(t, binary) {
		t.Skip("no reachable container engine")
	}
	if out, err := exec.Command(binary, "image", "inspect", image).CombinedOutput(); err != nil {
		t.Skipf("image %s unavailable: %v: %s", image, err, out)
	}
	canCreateContainers(t, binary, image)
	r, err := New(binary, image, "")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	ctx := context.Background()

	var captured domain.SessionRuntime
	res, err := r.Run(ctx, ports.RunRequest{
		SessionID: domain.ID("sess_containerok"),
		Argv:      []string{"/bin/sh", "-c", "echo marker-inside-container && exit 7"},
		Dir:       dir,
		Timeout:   2 * time.Minute,
		OnStarted: func(rt domain.SessionRuntime) error { captured = rt; return nil },
	})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res.ExitCode != 7 || res.TimedOut || res.Canceled {
		t.Fatalf("result = %+v, want exit code 7", res)
	}
	if captured.RunnerSession != "agents-sess_containerok" {
		t.Fatalf("runtime container name = %q", captured.RunnerSession)
	}
	// --rm removes the container after exit; inspect must report not-running.
	if r.IsRunning(captured) {
		t.Fatal("removed container still reported running")
	}

	// Long-running container cancelled by handle.
	block := make(chan struct{})
	var liveRT domain.SessionRuntime
	go func() {
		_, _ = r.Run(ctx, ports.RunRequest{
			SessionID: domain.ID("sess_containerlive"),
			Argv:      []string{"/bin/sh", "-c", "sleep 120"},
			Dir:       dir,
			Timeout:   5 * time.Minute,
			OnStarted: func(rt domain.SessionRuntime) error { liveRT = rt; close(block); return nil },
		})
	}()
	select {
	case <-block:
	case <-time.After(60 * time.Second):
		t.Fatal("container never signalled started")
	}
	if !r.IsRunning(liveRT) {
		t.Fatal("long-running container not reported as running")
	}
	cancelCtx, c := context.WithTimeout(ctx, 30*time.Second)
	defer c()
	if err := r.Cancel(cancelCtx, liveRT); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) && r.IsRunning(liveRT) {
		time.Sleep(200 * time.Millisecond)
	}
	if r.IsRunning(liveRT) {
		t.Fatal("container still running after cancellation")
	}
}

// TestRunWithHostDirectoryMounted proves the single-bind-mount contract: the
// host session directory is visible at the mount target inside the container.
func TestRunWithHostDirectoryMounted(t *testing.T) {
	const binary, image = "docker", "alpine:3.20@sha256:d9e853e87e55526f6b2917df91a2115c36dd7c696a35be12163d44e6e2a4b6bc"
	if !daemonAvailable(t, binary) {
		t.Skip("no reachable container engine")
	}
	if out, err := exec.Command(binary, "image", "inspect", image).CombinedOutput(); err != nil {
		t.Skipf("image unavailable: %s", out)
	}
	canCreateContainers(t, binary, image)
	r, err := New(binary, image, "")
	if err != nil {
		t.Fatal(err)
	}
	hostDir := t.TempDir()
	markerPath := filepath.Join(hostDir, "written-in-container")
	res, err := r.Run(context.Background(), ports.RunRequest{
		SessionID: domain.ID("sess_mountcheck"),
		Argv:      []string{"/bin/sh", "-c", "printf content > /workspace/written-in-container"},
		Dir:       hostDir,
		Timeout:   2 * time.Minute,
	})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("mounted run failed: %+v err=%v", res, err)
	}
	b, err := os.ReadFile(markerPath)
	if err != nil || strings.TrimSpace(string(b)) != "content" {
		t.Fatalf("host directory was not mounted into the container: %v %q", err, b)
	}
}
