package kilo_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	cfgv2 "github.com/rzv/agents-orchestrator/internal/config/v2"
	v2 "github.com/rzv/agents-orchestrator/internal/runner/v2"
	"github.com/rzv/agents-orchestrator/internal/harness/kilo"
)

func defaultProfile() cfgv2.CLIProfile {
	return cfgv2.CLIProfile{
		Kind:   cfgv2.CLIKindKilo,
		Binary: "/usr/local/bin/kilo",
		Launch: cfgv2.CLIProfileLaunch{
			SupportedFlags: []string{
				"--agent {{.AgentName}}",
				"--worktree {{.Worktree}}",
			},
		},
	}
}

func defaultAgentConfig() cfgv2.AgentProfileConfig {
	return cfgv2.AgentProfileConfig{
		DefaultMode: string(domainSessionModeAutonomous),
		Permissions: []string{"bash", "write:allow", "read"},
	}
}

const domainSessionModeAutonomous = "autonomous"

func TestKiloHarnessPrepare(t *testing.T) {
	profile := defaultProfile()
	agentCfg := defaultAgentConfig()
	h := kilo.New(profile, agentCfg, "test-project")

	req := &v2.HarnessPrepareRequest{
		SessionID:    "session-001",
		Prompt:       "fix the bug in login",
		Mode:         "interactive",
		WorktreePath: "/tmp/test-worktree",
		RunnerEnv: map[string]string{
			"FOO": "bar",
		},
	}

	inv, err := h.Prepare(context.Background(), req)
	if err != nil {
		t.Fatalf("Prepare() error = %v", err)
	}
	if inv == nil {
		t.Fatal("Prepare() returned nil invocation")
	}

	if len(inv.Command) < 3 {
		t.Fatalf("expected at least 3 command args, got %d: %v", len(inv.Command), inv.Command)
	}
	if inv.Command[0] != "/usr/local/bin/kilo" {
		t.Errorf("command[0] = %q, want /usr/local/bin/kilo", inv.Command[0])
	}
	if inv.Command[1] != "run" {
		t.Errorf("command[1] = %q, want run", inv.Command[1])
	}
	if inv.Command[2] != "fix the bug in login" {
		t.Errorf("command[2] = %q, want prompt", inv.Command[2])
	}

	hasAgentFlag := false
	hasWorktreeFlag := false
	for _, a := range inv.Command {
		if strings.Contains(a, "--agent orchestrator-agent") {
			hasAgentFlag = true
		}
		if strings.Contains(a, "--worktree /tmp/test-worktree") {
			hasWorktreeFlag = true
		}
	}
	if !hasAgentFlag {
		t.Error("command missing --agent flag")
	}
	if !hasWorktreeFlag {
		t.Error("command missing --worktree flag")
	}

	if inv.Workdir != "/tmp/test-worktree" {
		t.Errorf("Workdir = %q, want /tmp/test-worktree", inv.Workdir)
	}

	if inv.Env["KILO_CONFIG"] == "" {
		t.Error("KILO_CONFIG env var not set")
	}
	if inv.Env["KILO_CONFIG_DIR"] == "" {
		t.Error("KILO_CONFIG_DIR env var not set")
	}
	if inv.Env["FOO"] != "bar" {
		t.Errorf("FOO env = %q, want bar", inv.Env["FOO"])
	}

	if len(inv.ConfigRefs) != 2 {
		t.Errorf("expected 2 ConfigRefs, got %d", len(inv.ConfigRefs))
	}
	if len(inv.ConfigHashes) != 2 {
		t.Errorf("expected 2 ConfigHashes, got %d", len(inv.ConfigHashes))
	}
	if !strings.HasSuffix(inv.ResultPath, "session-001.json") {
		t.Errorf("ResultPath = %q, should end with session-001.json", inv.ResultPath)
	}
}

func TestKiloHarnessPrepareMissingBinary(t *testing.T) {
	profile := defaultProfile()
	profile.Binary = ""
	agentCfg := defaultAgentConfig()
	h := kilo.New(profile, agentCfg, "test-project")

	_, err := h.Prepare(context.Background(), &v2.HarnessPrepareRequest{
		SessionID: "s1",
		Prompt:    "test",
		Mode:      "autonomous",
	})
	if err == nil {
		t.Fatal("expected error for empty binary, got nil")
	}
}

func TestKiloConfigGeneration(t *testing.T) {
	profile := defaultProfile()
	agentCfg := defaultAgentConfig()
	h := kilo.New(profile, agentCfg, "test-project")

	req := &v2.HarnessPrepareRequest{
		SessionID:    "session-config",
		Prompt:       "write tests",
		Mode:         "autonomous",
		WorktreePath: "/tmp/worktree",
	}

	inv, err := h.Prepare(context.Background(), req)
	if err != nil {
		t.Fatalf("Prepare() error = %v", err)
	}

	if len(inv.ConfigRefs) != 2 {
		t.Fatalf("expected 2 config refs, got %d", len(inv.ConfigRefs))
	}

	kiloConfigPath := inv.ConfigRefs[0]
	agentMDPath := inv.ConfigRefs[1]

	kiloData, err := os.ReadFile(kiloConfigPath)
	if err != nil {
		t.Fatalf("read kilo.jsonc: %v", err)
	}
	var kiloConfig map[string]interface{}
	if err := json.Unmarshal(kiloData, &kiloConfig); err != nil {
		t.Fatalf("parse kilo.jsonc: %v", err)
	}

	agentBlock, ok := kiloConfig["agent"].(map[string]interface{})
	if !ok {
		t.Fatal("kilo.jsonc missing 'agent' block")
	}

	oa, ok := agentBlock["orchestrator-agent"].(map[string]interface{})
	if !ok {
		t.Fatal("kilo.jsonc missing 'orchestrator-agent'")
	}

	if oa["mode"] != "autonomous" {
		t.Errorf("oa.mode = %q, want autonomous", oa["mode"])
	}
	if oa["prompt"] != "write tests" {
		t.Errorf("oa.prompt = %q, want write tests", oa["prompt"])
	}
	if oa["dir"] != "/tmp/worktree" {
		t.Errorf("oa.dir = %q, want /tmp/worktree", oa["dir"])
	}

	perms, ok := oa["permission"].(map[string]interface{})
	if !ok {
		t.Fatal("oa missing permission block")
	}
	if perms["bash"] != "ask" {
		t.Errorf("permission bash = %q, want ask", perms["bash"])
	}
	if perms["write"] != "allow" {
		t.Errorf("permission write = %q, want allow", perms["write"])
	}
	if perms["read"] != "allow" {
		t.Errorf("permission read = %q, want allow", perms["read"])
	}

	agentData, err := os.ReadFile(agentMDPath)
	if err != nil {
		t.Fatalf("read agent md: %v", err)
	}
	agentContent := string(agentData)
	if !strings.Contains(agentContent, "name: orchestrator-agent") {
		t.Error("agent md missing name")
	}
	if !strings.Contains(agentContent, "mode: autonomous") {
		t.Error("agent md missing mode")
	}
	if !strings.Contains(agentContent, "write tests") {
		t.Error("agent md missing prompt")
	}

	hash := sha256.Sum256(kiloData)
	if inv.ConfigHashes[0] != hex.EncodeToString(hash[:]) {
		t.Error("ConfigHashes[0] does not match kilo.jsonc sha256")
	}
	agentHash := sha256.Sum256(agentData)
	if inv.ConfigHashes[1] != hex.EncodeToString(agentHash[:]) {
		t.Error("ConfigHashes[1] does not match agent.md sha256")
	}
}

func TestKiloConfigGenerationNoWorktree(t *testing.T) {
	profile := defaultProfile()
	agentCfg := defaultAgentConfig()
	h := kilo.New(profile, agentCfg, "test-project")

	req := &v2.HarnessPrepareRequest{
		SessionID: "session-no-wt",
		Prompt:    "analyze code",
		Mode:      "interactive",
	}

	inv, err := h.Prepare(context.Background(), req)
	if err != nil {
		t.Fatalf("Prepare() error = %v", err)
	}

	kiloData, err := os.ReadFile(inv.ConfigRefs[0])
	if err != nil {
		t.Fatalf("read kilo.jsonc: %v", err)
	}

	var kiloConfig map[string]interface{}
	if err := json.Unmarshal(kiloData, &kiloConfig); err != nil {
		t.Fatalf("parse kilo.jsonc: %v", err)
	}

	agentBlock := kiloConfig["agent"].(map[string]interface{})
	oa := agentBlock["orchestrator-agent"].(map[string]interface{})

	if _, hasDir := oa["dir"]; hasDir {
		t.Error("dir should not be set when WorktreePath is empty")
	}

	if oa["mode"] != "interactive" {
		t.Errorf("mode = %q, want interactive", oa["mode"])
	}
}

func TestPermissionMapping(t *testing.T) {
	tests := []struct {
		name     string
		perms    []string
		expected map[string]string
	}{
		{
			name:     "default permissions",
			perms:    []string{"bash", "write:allow", "read"},
			expected: map[string]string{"bash": "ask", "write": "allow", "read": "allow"},
		},
		{
			name:     "empty permissions uses defaults",
			perms:    []string{},
			expected: map[string]string{"read": "allow", "bash": "ask"},
		},
		{
			name:     "custom colon permissions",
			perms:    []string{"api:deny", "network:allow"},
			expected: map[string]string{"api": "deny", "network": "allow"},
		},
		{
			name:     "bash prefix mapping",
			perms:    []string{"bash:deny"},
			expected: map[string]string{"bash": "deny"},
		},
		{
			name:     "read prefix mapping",
			perms:    []string{"read:ask"},
			expected: map[string]string{"read": "ask"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			profile := defaultProfile()
			agentCfg := cfgv2.AgentProfileConfig{
				Permissions: tt.perms,
			}
			h := kilo.New(profile, agentCfg, "test-project")

			inv, err := h.Prepare(context.Background(), &v2.HarnessPrepareRequest{
				SessionID: "session-perms-" + tt.name,
				Prompt:    "test",
				Mode:      "autonomous",
			})
			if err != nil {
				t.Fatalf("Prepare() error = %v", err)
			}

			kiloData, err := os.ReadFile(inv.ConfigRefs[0])
			if err != nil {
				t.Fatalf("read kilo.jsonc: %v", err)
			}
			var kiloConfig map[string]interface{}
			json.Unmarshal(kiloData, &kiloConfig)

			agentBlock := kiloConfig["agent"].(map[string]interface{})
			oa := agentBlock["orchestrator-agent"].(map[string]interface{})
			permsMap, ok := oa["permission"].(map[string]interface{})
			if !ok {
				t.Fatal("missing permission block")
			}

			for k, v := range tt.expected {
				got, exists := permsMap[k]
				if !exists {
					t.Errorf("missing permission key %q", k)
					continue
				}
				if got != v {
					t.Errorf("permission[%q] = %q, want %q", k, got, v)
				}
			}

			if len(permsMap) != len(tt.expected) {
				t.Errorf("expected %d permission entries, got %d", len(tt.expected), len(permsMap))
			}
		})
	}
}

func TestProbeBinaryMissing(t *testing.T) {
	profile := defaultProfile()
	profile.Binary = "kilo-does-not-exist-xyz"
	profile.VersionProbe = "kilo-does-not-exist-xyz --version"
	profile.FlagProbe = "kilo-does-not-exist-xyz --help"
	agentCfg := defaultAgentConfig()
	h := kilo.New(profile, agentCfg, "test-project")

	info, err := h.ProbeBinary(context.Background())
	if err != nil {
		t.Fatalf("ProbeBinary() unexpected error: %v", err)
	}
	if info == nil {
		t.Fatal("ProbeBinary() returned nil info")
	}
	if info.Binary != "kilo-does-not-exist-xyz" {
		t.Errorf("Binary = %q, want kilo-does-not-exist-xyz", info.Binary)
	}
	if info.Available {
		t.Error("binary should not be available")
	}
	if info.Error == "" {
		t.Error("error field should be populated when binary is missing")
	}
}

// writeFakeBinary writes an executable shell script to dir/name and returns
// its absolute path. The script body is appended after a #!/bin/sh shebang.
func writeFakeBinary(t *testing.T, dir, name, script string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	content := "#!/bin/sh\n" + script
	if err := os.WriteFile(path, []byte(content), 0755); err != nil {
		t.Fatalf("write fake binary %q: %v", path, err)
	}
	// chmod explicitly so umask does not strip the executable bit, which would
	// make exec.LookPath reject the binary with "permission denied".
	if err := os.Chmod(path, 0755); err != nil {
		t.Fatalf("chmod fake binary %q: %v", path, err)
	}
	return path
}

// fakeKiloScript is a versatile fake kilo binary that responds to --version
// and --help probes and otherwise exits 0.
const fakeKiloScript = `case "$1" in
  --version)
    echo "kilo version 1.5.0"
    ;;
  --help)
    cat <<'EOF'
Usage: kilo [options]

Options:
  --agent string        Agent name to invoke
  --model string        Model identifier to use
  --dir string          Working directory
  --prompt-file string  Read prompt from file
  --help                Show this help message
EOF
    ;;
  *)
    exit 0
    ;;
esac
`

// writeHelpFile writes help text to a file under a temp dir and returns its
// path. It is intended to be fed to a FlagProbe of the form "cat <path>".
func writeHelpFile(t *testing.T, help string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "help.txt")
	if err := os.WriteFile(path, []byte(help), 0600); err != nil {
		t.Fatalf("write help file: %v", err)
	}
	return path
}

func TestProbeBinaryFoundWithVersion(t *testing.T) {
	// Use a real binary on PATH for availability; the version probe runs its
	// own command line, so it does not need to be the same binary.
	profile := defaultProfile()
	profile.Binary = "echo"
	profile.VersionProbe = "echo kilo version 1.5.0"
	profile.FlagProbe = ""
	agentCfg := defaultAgentConfig()
	h := kilo.New(profile, agentCfg, "test-project")

	info, err := h.ProbeBinary(context.Background())
	if err != nil {
		t.Fatalf("ProbeBinary() unexpected error: %v", err)
	}
	if info == nil {
		t.Fatal("ProbeBinary() returned nil info")
	}
	if !info.Available {
		t.Error("expected Available=true for echo binary")
	}
	if info.Version != "kilo version 1.5.0" {
		t.Errorf("Version = %q, want %q", info.Version, "kilo version 1.5.0")
	}
	if info.Error != "" {
		t.Errorf("unexpected Error = %q", info.Error)
	}
}

func TestBinaryProbeFlagParsing(t *testing.T) {
	help := `Usage: kilo [options]

Options:
  --agent string        Agent name to invoke
  --model string        Model identifier to use
  --dir string          Working directory
  --prompt-file string  Read prompt from file
  --help                Show this help message
`
	helpFile := writeHelpFile(t, help)

	profile := defaultProfile()
	profile.Binary = "echo"
	profile.VersionProbe = ""
	profile.FlagProbe = "cat " + helpFile
	agentCfg := defaultAgentConfig()
	h := kilo.New(profile, agentCfg, "test-project")

	info, err := h.ProbeBinary(context.Background())
	if err != nil {
		t.Fatalf("ProbeBinary() unexpected error: %v", err)
	}
	if !info.Available {
		t.Fatal("expected Available=true for echo binary")
	}

	expected := []string{"--agent", "--model", "--dir"}
	for _, e := range expected {
		found := false
		for _, f := range info.SupportedFlags {
			if f == e {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("expected probed flag %q in SupportedFlags: %v", e, info.SupportedFlags)
		}
	}
}

func TestProbeBinaryFailsGracefullyOnInvalidProbe(t *testing.T) {
	// Binary resolves (echo is on PATH) but the version probe command does not
	// exist, so the probe fails. ProbeBinary must not panic and must report the
	// failure gracefully via info.Error.
	profile := defaultProfile()
	profile.Binary = "echo"
	profile.VersionProbe = "nonexistent-probe-command-xyz --version"
	profile.FlagProbe = ""
	agentCfg := defaultAgentConfig()
	h := kilo.New(profile, agentCfg, "test-project")

	info, err := h.ProbeBinary(context.Background())

	if err != nil {
		t.Logf("ProbeBinary returned error: %v", err)
	}
	if info == nil {
		t.Fatal("ProbeBinary() returned nil info; expected graceful non-nil result")
	}
	if !info.Available {
		t.Error("expected Available=true since binary resolves, even if probe fails")
	}
	if info.Error == "" && err == nil {
		t.Error("expected either info.Error or err to be populated when probe command fails")
	}
}

func TestFakeKiloBinaryArgv(t *testing.T) {
	dir := t.TempDir()
	bin := writeFakeBinary(t, dir, "fake-kilo-argv", fakeKiloScript)

	profile := defaultProfile()
	profile.Binary = bin
	profile.VersionProbe = ""
	profile.FlagProbe = ""
	agentCfg := defaultAgentConfig()
	h := kilo.New(profile, agentCfg, "test-project")

	req := &v2.HarnessPrepareRequest{
		SessionID:    "session-argv",
		Prompt:       "fix the bug",
		Mode:         "autonomous",
		WorktreePath: "/tmp/wt-argv",
	}

	inv, err := h.Prepare(context.Background(), req)
	if err != nil {
		t.Fatalf("Prepare() error = %v", err)
	}
	if len(inv.Command) < 3 {
		t.Fatalf("expected at least 3 command args, got %d: %v", len(inv.Command), inv.Command)
	}
	if inv.Command[0] != bin {
		t.Errorf("Command[0] = %q, want %q", inv.Command[0], bin)
	}
	if inv.Command[1] != "run" {
		t.Errorf("Command[1] = %q, want run", inv.Command[1])
	}
	if inv.Command[2] != "fix the bug" {
		t.Errorf("Command[2] = %q, want prompt", inv.Command[2])
	}
}

func TestFakeKiloBinaryEnv(t *testing.T) {
	dir := t.TempDir()
	bin := writeFakeBinary(t, dir, "fake-kilo-env", fakeKiloScript)

	profile := defaultProfile()
	profile.Binary = bin
	profile.VersionProbe = ""
	profile.FlagProbe = ""
	agentCfg := defaultAgentConfig()
	h := kilo.New(profile, agentCfg, "test-project")

	req := &v2.HarnessPrepareRequest{
		SessionID: "session-env",
		Prompt:    "do the thing",
		Mode:      "autonomous",
	}

	inv, err := h.Prepare(context.Background(), req)
	if err != nil {
		t.Fatalf("Prepare() error = %v", err)
	}

	for _, key := range []string{"KILO_CONFIG", "KILO_CONFIG_DIR", "KILO_CONFIG_CONTENT"} {
		if v, ok := inv.Env[key]; !ok || v == "" {
			t.Errorf("env missing non-empty %q (got %q)", key, v)
		}
	}

	if !strings.HasPrefix(inv.Env["KILO_CONFIG"], inv.Env["KILO_CONFIG_DIR"]) {
		t.Errorf("KILO_CONFIG %q should be inside KILO_CONFIG_DIR %q",
			inv.Env["KILO_CONFIG"], inv.Env["KILO_CONFIG_DIR"])
	}
}

func TestFilterSupportedFlags(t *testing.T) {
	t.Run("intersects configured with probed flags", func(t *testing.T) {
		// help advertises --agent and --worktree but NOT --model, so --model
		// should be filtered out of the configured flag set.
		help := `Usage: kilo [options]
  --agent string        Agent name to invoke
  --worktree string     Working directory
  --help                Show this help message
`
		helpFile := writeHelpFile(t, help)

		profile := defaultProfile()
		profile.Binary = "echo"
		profile.VersionProbe = ""
		profile.FlagProbe = "cat " + helpFile
		// configured flags include --model which is NOT in the probed help output
		profile.Launch.SupportedFlags = []string{
			"--agent {{.AgentName}}",
			"--worktree {{.Worktree}}",
			"--model {{.Model}}",
		}
		agentCfg := defaultAgentConfig()
		h := kilo.New(profile, agentCfg, "test-project")

		inv, err := h.Prepare(context.Background(), &v2.HarnessPrepareRequest{
			SessionID:    "session-filter",
			Prompt:       "prompt",
			Mode:         "autonomous",
			WorktreePath: "/tmp/wt-filter",
		})
		if err != nil {
			t.Fatalf("Prepare() error = %v", err)
		}

		cmdStr := strings.Join(inv.Command, " ")
		if !strings.Contains(cmdStr, "--agent orchestrator-agent") {
			t.Errorf("expected --agent flag in command: %s", cmdStr)
		}
		if !strings.Contains(cmdStr, "--worktree /tmp/wt-filter") {
			t.Errorf("expected --worktree flag in command: %s", cmdStr)
		}
		if strings.Contains(cmdStr, "--model") {
			t.Errorf("--model should be filtered out (not in probed flags): %s", cmdStr)
		}
	})

	t.Run("empty probed flags returns all configured", func(t *testing.T) {
		profile := defaultProfile()
		profile.Binary = "echo"
		profile.VersionProbe = ""
		profile.FlagProbe = "" // no flag probe → probed flags empty
		profile.Launch.SupportedFlags = []string{
			"--agent {{.AgentName}}",
			"--worktree {{.Worktree}}",
			"--model {{.Model}}",
		}
		agentCfg := defaultAgentConfig()
		h := kilo.New(profile, agentCfg, "test-project")

		inv, err := h.Prepare(context.Background(), &v2.HarnessPrepareRequest{
			SessionID:    "session-filter-all",
			Prompt:       "prompt",
			Mode:         "autonomous",
			WorktreePath: "/tmp/wt-filter-all",
		})
		if err != nil {
			t.Fatalf("Prepare() error = %v", err)
		}

		cmdStr := strings.Join(inv.Command, " ")
		for _, want := range []string{"--agent orchestrator-agent", "--worktree /tmp/wt-filter-all", "--model"} {
			if !strings.Contains(cmdStr, want) {
				t.Errorf("expected %q in command when probed flags empty: %s", want, cmdStr)
			}
		}
	})
}

func TestPromptFileGeneration(t *testing.T) {
	dir := t.TempDir()
	bin := writeFakeBinary(t, dir, "fake-kilo-promptfile", fakeKiloScript)

	profile := defaultProfile()
	profile.Binary = bin
	profile.VersionProbe = ""
	profile.FlagProbe = ""
	agentCfg := defaultAgentConfig()
	h := kilo.New(profile, agentCfg, "test-project")

	longPrompt := strings.Repeat("a", 1050) // exceeds promptFileThreshold (1000)
	req := &v2.HarnessPrepareRequest{
		SessionID: "session-promptfile",
		Prompt:    longPrompt,
		Mode:      "autonomous",
	}

	inv, err := h.Prepare(context.Background(), req)
	if err != nil {
		t.Fatalf("Prepare() error = %v", err)
	}

	if len(inv.Command) < 4 {
		t.Fatalf("expected at least 4 command args for prompt-file, got %d: %v", len(inv.Command), inv.Command)
	}
	if inv.Command[1] != "run" {
		t.Errorf("Command[1] = %q, want run", inv.Command[1])
	}
	if inv.Command[2] != "--prompt-file" {
		t.Errorf("Command[2] = %q, want --prompt-file", inv.Command[2])
	}
	promptFilePath := inv.Command[3]
	if promptFilePath == "" {
		t.Fatal("expected prompt file path in Command[3]")
	}
	if _, err := os.Stat(promptFilePath); err != nil {
		t.Errorf("prompt file %q not written: %v", promptFilePath, err)
	}
	data, err := os.ReadFile(promptFilePath)
	if err != nil {
		t.Fatalf("read prompt file: %v", err)
	}
	if string(data) != longPrompt {
		t.Errorf("prompt file content len = %d, want %d", len(data), len(longPrompt))
	}

	// kilo.jsonc + agent.md + prompt.txt
	if len(inv.ConfigRefs) != 3 {
		t.Errorf("expected 3 ConfigRefs with prompt file, got %d: %v", len(inv.ConfigRefs), inv.ConfigRefs)
	}
	if len(inv.ConfigHashes) != 3 {
		t.Errorf("expected 3 ConfigHashes with prompt file, got %d", len(inv.ConfigHashes))
	}
	if inv.ConfigRefs[2] != promptFilePath {
		t.Errorf("ConfigRefs[2] = %q, want %q", inv.ConfigRefs[2], promptFilePath)
	}
}

func TestKiloConfigContentEnv(t *testing.T) {
	dir := t.TempDir()
	bin := writeFakeBinary(t, dir, "fake-kilo-content", fakeKiloScript)

	profile := defaultProfile()
	profile.Binary = bin
	profile.VersionProbe = ""
	profile.FlagProbe = ""
	agentCfg := defaultAgentConfig()
	h := kilo.New(profile, agentCfg, "test-project")

	req := &v2.HarnessPrepareRequest{
		SessionID: "session-content",
		Prompt:    "verify config content env",
		Mode:      "autonomous",
	}

	inv, err := h.Prepare(context.Background(), req)
	if err != nil {
		t.Fatalf("Prepare() error = %v", err)
	}

	content := inv.Env["KILO_CONFIG_CONTENT"]
	if content == "" {
		t.Fatal("KILO_CONFIG_CONTENT env var is empty")
	}

	var parsed map[string]interface{}
	if err := json.Unmarshal([]byte(content), &parsed); err != nil {
		t.Fatalf("KILO_CONFIG_CONTENT is not valid JSON: %v", err)
	}
	if parsed["$schema"] != "https://kilo.ai/config.json" {
		t.Errorf("KILO_CONFIG_CONTENT $schema = %v, want https://kilo.ai/config.json", parsed["$schema"])
	}
	agentBlock, ok := parsed["agent"].(map[string]interface{})
	if !ok {
		t.Fatal("KILO_CONFIG_CONTENT missing agent block")
	}
	oa, ok := agentBlock["orchestrator-agent"].(map[string]interface{})
	if !ok {
		t.Fatal("KILO_CONFIG_CONTENT missing orchestrator-agent")
	}
	if oa["mode"] != "autonomous" {
		t.Errorf("KILO_CONFIG_CONTENT mode = %v, want autonomous", oa["mode"])
	}

	// KILO_CONFIG_CONTENT must match the on-disk kilo.jsonc content
	fileData, err := os.ReadFile(inv.Env["KILO_CONFIG"])
	if err != nil {
		t.Fatalf("read kilo.jsonc: %v", err)
	}
	if content != string(fileData) {
		t.Errorf("KILO_CONFIG_CONTENT does not match kilo.jsonc file content (len %d vs %d)",
			len(content), len(fileData))
	}
}

func TestResultCollectors(t *testing.T) {
	profile := defaultProfile()
	agentCfg := defaultAgentConfig()
	h := kilo.New(profile, agentCfg, "test-project")

	collectors := h.ResultCollectors()
	if len(collectors) != 2 {
		t.Fatalf("expected 2 collectors, got %d", len(collectors))
	}

	exitCol := collectors[0]
	resultCol := collectors[1]

	_, err := exitCol.Collect(context.Background(), nil, &v2.HarnessInvocation{})
	if err == nil {
		t.Error("exitCodeCollector should return error (collected at runner level)")
	}

	_, err = resultCol.Collect(context.Background(), nil, &v2.HarnessInvocation{ResultPath: ""})
	if err == nil {
		t.Error("resultFileCollector should return error with empty ResultPath")
	}

	tmpDir := t.TempDir()
	resultFile := filepath.Join(tmpDir, "result.json")
	resultData := map[string]interface{}{
		"status":  "succeeded",
		"summary": "All tests passed",
	}
	data, _ := json.MarshalIndent(resultData, "", "  ")
	os.WriteFile(resultFile, data, 0600)

	sessionResult, err := resultCol.Collect(context.Background(), nil, &v2.HarnessInvocation{
		ResultPath: resultFile,
	})
	if err != nil {
		t.Fatalf("resultFileCollector.Collect() error = %v", err)
	}
	if sessionResult.Status != "succeeded" {
		t.Errorf("Status = %q, want succeeded", sessionResult.Status)
	}
	if sessionResult.ResultType != "file" {
		t.Errorf("ResultType = %q, want file", sessionResult.ResultType)
	}
	if !strings.Contains(sessionResult.RawData, "All tests passed") {
		t.Error("RawData missing expected content")
	}
}
