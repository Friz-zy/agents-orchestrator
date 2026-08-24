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
		{"docker", ""}, // image is mandatory for the container runner
	} {
		if _, err := New(bad.binary, bad.image, ""); err == nil {
			t.Fatalf("New(%q,%q) accepted", bad.binary, bad.image)
		}
	}
	r, err := New("podman", "alpine:3.20", "")
	if err != nil || r.Type() != domain.RunnerTypeContainer {
		t.Fatalf("New defaults: %v", err)
	}
}

func TestBuildRunArgsShape(t *testing.T) {
	r, err := New("docker", "alpine:3.20@sha256:abcdef0123456789", "/workspace")
	if err != nil {
		t.Fatal(err)
	}
	args := r.buildRunArgs("agents-sess_x", "/tmp/env", "/host/dir", []string{"/bin/echo", "hi"})
	want := []string{"run", "--rm", "--name", "agents-sess_x", "--env-file", "/tmp/env",
		"--workdir", "/workspace", "-v", "/host/dir:/workspace", "alpine:3.20@sha256:abcdef0123456789",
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
	const image = "alpine:3.20"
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
	const binary, image = "docker", "alpine:3.20"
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
