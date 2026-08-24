package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestCLIProxyProviders covers Stage 5.1 status exposure through the real
// binary: registered providers report credential states, secret values never
// surface, and the command fails with guidance when the proxy is disabled.
func TestCLIProxyProviders(t *testing.T) {
	workdir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(workdir, ".agents-cli-proxy-test")
	t.Cleanup(func() { _ = os.Remove(bin) })
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build CLI: %v: %s", err, out)
	}

	data := filepath.Join(t.TempDir(), "data")
	runStdin := func(stdin string, args ...string) (string, error) {
		t.Helper()
		cmd := exec.Command(bin, args...)
		cmd.Stdin = strings.NewReader(stdin)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	run := func(args ...string) string {
		t.Helper()
		out, err := runStdin("", args...)
		if err != nil {
			t.Fatalf("agents %v: %v: %s", args, err, out)
		}
		return out
	}

	const token = "proxy-status-e2e-secret"

	run("init", "--data-dir", data)
	projectID := outputID(t, run("project", "register", "--data-dir", data,
		"--name", "p", "--resource-type", "git_repo", "--resource-uri", t.TempDir()), `project id:\s+(\S+)`)
	runStdin(token+"\n", "vault", "put", "--data-dir", data, "--project", projectID, "--id", "upstream-key")

	// Disabled proxy: the administrative command guides instead of guessing.
	disabledOut, err := runStdin("", "proxy", "providers", "--data-dir", data)
	if err == nil || !strings.Contains(disabledOut, "not enabled") {
		t.Fatalf("disabled-proxy guidance wrong: %q (%v)", disabledOut, err)
	}

	configPath := filepath.Join(data, "config.yaml")
	config, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	scope := "project:" + strings.TrimPrefix(projectID, "proj_")
	_ = scope
	config = append(config, []byte(`
provider_proxy:
  enabled: true
  max_request_bytes: 1048576
  providers:
    - name: upstream-a
      base_url: https://api.upstream.example/v1
      credential_ref:
        scope: project:`+projectID+`
        id: upstream-key
      models: ["m-1"]
      enabled: true
    - name: upstream-off
      base_url: https://api.off.example/v1
      credential_ref:
        scope: project:`+projectID+`
        id: upstream-key
      enabled: false
`)...)
	if err := os.WriteFile(configPath, config, 0o600); err != nil {
		t.Fatal(err)
	}

	out := run("proxy", "providers", "--data-dir", data)
	for _, want := range []string{
		"upstream-a",
		"state:    configured",
		"upstream-off",
		"state:    disabled",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("providers output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, token) {
		t.Fatal("provider status leaks secret value")
	}

	// Registration is audited at node level (visible in the global trail).
	audit := run("audit", "read", "--data-dir", data)
	if !strings.Contains(audit, "action=proxy.provider_registered") || strings.Contains(audit, token) {
		t.Fatalf("audit registration missing or leaking:\n%s", audit)
	}
}
