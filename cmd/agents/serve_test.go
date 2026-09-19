package main

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestCLIServeUsesDataDirFlag is the regression test for the serve data-dir
// wiring bug: main extracts the global --data-dir before dispatch, and it
// must reach bootstrap instead of silently falling back to ~/.agents.
func TestCLIServeUsesDataDirFlag(t *testing.T) {
	workdir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(workdir, ".agents-cli-serve-test")
	t.Cleanup(func() { _ = os.Remove(bin) })
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build CLI: %v: %s", err, out)
	}

	home := t.TempDir()
	data := filepath.Join(t.TempDir(), "data")
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, args...)
		cmd.Env = append(os.Environ(), "HOME="+home)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("agents %v: %v: %s", args, err, out)
		}
		return string(out)
	}
	run("init", "--data-dir", data)

	addr := freeLocalAddr(t)
	cmd := exec.Command(bin, "serve", "--addr", addr, "--data-dir", data)
	cmd.Env = append(os.Environ(), "HOME="+home)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _, _ = cmd.Process.Wait() })

	waitForEndpoint(t, "http://"+addr+"/api/v1/health", `"status":"ok"`)
	waitForEndpoint(t, "http://"+addr+"/api/v1/readiness", `"status":"ready"`)
}

// TestCLIServeFailsWithoutResolvableDataDir proves the resolution chain still
// ends in an error when no explicit dir, no ORCHESTRATOR_DATA_DIR and no HOME
// exist, so the fix above cannot mask a silent fallback.
func TestCLIServeFailsWithoutResolvableDataDir(t *testing.T) {
	workdir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(workdir, ".agents-cli-serve-negative-test")
	t.Cleanup(func() { _ = os.Remove(bin) })
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build CLI: %v: %s", err, out)
	}

	cmd := exec.Command(bin, "serve", "--addr", freeLocalAddr(t))
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "ORCHESTRATOR_DATA_DIR="}
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("serve without resolvable data dir unexpectedly succeeded: %s", out)
	}
}

// freeLocalAddr reserves an ephemeral loopback port and releases it so a
// subprocess can bind it immediately afterwards.
func freeLocalAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

func waitForEndpoint(t *testing.T, url, wantSubstr string) {
	t.Helper()
	client := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(15 * time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		resp, err := client.Get(url)
		if err == nil {
			body, readErr := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if readErr == nil && resp.StatusCode == http.StatusOK && strings.Contains(string(body), wantSubstr) {
				return
			}
			lastErr = &endpointError{url: url, status: resp.StatusCode, body: string(body)}
		} else {
			lastErr = err
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("endpoint not ready: %v", lastErr)
}

type endpointError struct {
	url    string
	status int
	body   string
}

func (e *endpointError) Error() string {
	return e.url + ": status=" + fmt.Sprintf("%d", e.status) + " body=" + e.body
}
