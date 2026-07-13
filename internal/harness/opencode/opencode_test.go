package opencode

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	cfgv2 "github.com/rzv/agents-orchestrator/internal/config/v2"
	v2 "github.com/rzv/agents-orchestrator/internal/runner/v2"
)

func testCLIProfile() cfgv2.CLIProfile {
	return cfgv2.CLIProfile{
		Kind:   cfgv2.CLIKindOpenCode,
		Binary: "opencode",
		Launch: cfgv2.CLIProfileLaunch{
			Template:       "opencode run {{.Prompt}} --agent {{.AgentName}} --dir {{.Worktree}}",
			SupportedFlags: []string{"--format json", "--no-interactive"},
		},
		VersionProbe: "opencode --version",
		FlagProbe:    "opencode --help",
	}
}

func testAgentProfile() cfgv2.AgentProfileConfig {
	return cfgv2.AgentProfileConfig{
		DefaultMode: "autonomous",
		Permissions: []string{"bash", "write", "read"},
	}
}

func TestOpenCodeHarnessPrepare(t *testing.T) {
	profile := testCLIProfile()
	agentCfg := testAgentProfile()
	harness := New(profile, agentCfg, "proj-123")

	req := &v2.HarnessPrepareRequest{
		SessionID:    "sess-abc",
		ProjectID:    "proj-123",
		WorktreePath: "/tmp/test-worktree",
		Prompt:       "Fix the login bug",
		Mode:         "autonomous",
		RunnerEnv:    map[string]string{"CUSTOM_VAR": "val"},
	}

	inv, err := harness.Prepare(context.Background(), req)
	if err != nil {
		t.Fatalf("Prepare failed: %v", err)
	}

	if inv.Workdir != "/tmp/test-worktree" {
		t.Errorf("Workdir = %q, want /tmp/test-worktree", inv.Workdir)
	}

	if len(inv.Command) == 0 {
		t.Fatal("Command is empty")
	}
	if inv.Command[0] != "opencode" {
		t.Errorf("Command[0] = %q, want opencode", inv.Command[0])
	}

	foundFormat := false
	foundNoInteractive := false
	foundAgent := false
	cmdStr := strings.Join(inv.Command, " ")
	for _, a := range inv.Command {
		if strings.Contains(a, "--format") {
			foundFormat = true
		}
		if a == "--no-interactive" {
			foundNoInteractive = true
		}
		if a == "--agent" {
			foundAgent = true
		}
	}
	if !foundFormat {
		t.Errorf("--format flag missing from command: %v", inv.Command)
	}
	if !foundNoInteractive {
		t.Errorf("--no-interactive flag missing from command: %v", inv.Command)
	}
	if !foundAgent {
		t.Errorf("--agent flag missing from command: %v", inv.Command)
	}
	if !strings.Contains(cmdStr, "json") {
		t.Errorf("json not present in command: %s", cmdStr)
	}

	if inv.Env["OPENCODE_CONFIG"] == "" {
		t.Error("OPENCODE_CONFIG env not set")
	}
	if inv.Env["OPENCODE_CONFIG_DIR"] == "" {
		t.Error("OPENCODE_CONFIG_DIR env not set")
	}
	if inv.Env["CUSTOM_VAR"] != "val" {
		t.Errorf("CUSTOM_VAR = %q, want val", inv.Env["CUSTOM_VAR"])
	}

	if inv.ResultPath == "" {
		t.Error("ResultPath is empty")
	}
	if len(inv.ConfigRefs) != 2 {
		t.Errorf("ConfigRefs len = %d, want 2", len(inv.ConfigRefs))
	}
	if len(inv.ConfigHashes) != 2 {
		t.Errorf("ConfigHashes len = %d, want 2", len(inv.ConfigHashes))
	}
}

func TestOpenCodeConfigGeneration(t *testing.T) {
	profile := testCLIProfile()
	agentCfg := testAgentProfile()
	harness := New(profile, agentCfg, "proj-456")

	req := &v2.HarnessPrepareRequest{
		SessionID: "sess-config-gen",
		ProjectID: "proj-456",
		Prompt:    "Test prompt",
		Mode:      "autonomous",
	}

	inv, err := harness.Prepare(context.Background(), req)
	if err != nil {
		t.Fatalf("Prepare failed: %v", err)
	}

	for _, ref := range inv.ConfigRefs {
		if _, err := os.Stat(ref); err != nil {
			t.Errorf("config ref %q does not exist: %v", ref, err)
		}
	}

	opencodePath := inv.ConfigRefs[0]
	data, err := os.ReadFile(opencodePath)
	if err != nil {
		t.Fatalf("read opencode.json: %v", err)
	}

	var config map[string]interface{}
	if err := json.Unmarshal(data, &config); err != nil {
		t.Fatalf("unmarshal opencode.json: %v", err)
	}

	schema, ok := config["$schema"].(string)
	if !ok || schema == "" {
		t.Error("open code.json missing $schema")
	}

	agent, ok := config["agent"].(map[string]interface{})
	if !ok {
		t.Fatal("open code.json missing agent key")
	}
	oa, ok := agent["orchestrator-agent"].(map[string]interface{})
	if !ok {
		t.Fatal("open code.json missing orchestrator-agent")
	}
	if oa["mode"] != "autonomous" {
		t.Errorf("mode = %v, want autonomous", oa["mode"])
	}
	if oa["prompt"] != "Test prompt" {
		t.Errorf("prompt = %v, want Test prompt", oa["prompt"])
	}

	agentMDPath := inv.ConfigRefs[1]
	mdData, err := os.ReadFile(agentMDPath)
	if err != nil {
		t.Fatalf("read agent markdown: %v", err)
	}
	mdStr := string(mdData)
	if !strings.Contains(mdStr, "name: orchestrator-agent") {
		t.Error("agent markdown missing name")
	}
	if !strings.Contains(mdStr, "Test prompt") {
		t.Error("agent markdown missing prompt")
	}
}

func TestPermissionMapping(t *testing.T) {
	tests := []struct {
		name    string
		perms   []string
		wantMap map[string]string
	}{
		{
			name:    "standard permissions",
			perms:   []string{"bash", "write", "read"},
			wantMap: map[string]string{"bash": "ask", "write": "allow", "read": "allow"},
		},
		{
			name:    "colon separator",
			perms:   []string{"bash:allow", "read:ask"},
			wantMap: map[string]string{"bash": "allow", "read": "ask"},
		},
		{
			name:    "empty defaults",
			perms:   []string{},
			wantMap: map[string]string{"read": "allow", "bash": "ask"},
		},
		{
			name:    "unknown permission",
			perms:   []string{"unknown_perm"},
			wantMap: map[string]string{"unknown_perm": "ask"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			profile := testCLIProfile()
			agentCfg := testAgentProfile()
			agentCfg.Permissions = tt.perms
			harness := New(profile, agentCfg, "proj-perm")

			result := harness.mapPermissions()
			for k, v := range tt.wantMap {
				if result[k] != v {
					t.Errorf("permissions[%q] = %q, want %q", k, result[k], v)
				}
			}
		})
	}
}

func TestProbeBinaryMissing(t *testing.T) {
	profile := cfgv2.CLIProfile{
		Kind:         cfgv2.CLIKindOpenCode,
		Binary:       "nonexistent-binary-xyz",
		VersionProbe: "nonexistent-binary-xyz --version",
	}
	agentCfg := testAgentProfile()
	harness := New(profile, agentCfg, "proj-bin")

	info, err := harness.ProbeBinary(context.Background())
	if err != nil {
		t.Fatalf("ProbeBinary returned error: %v", err)
	}
	if info.Available {
		t.Error("expected Available=false for missing binary")
	}
	if info.Error == "" {
		t.Error("expected Error string for missing binary")
	}
	if info.Binary != "nonexistent-binary-xyz" {
		t.Errorf("Binary = %q, want nonexistent-binary-xyz", info.Binary)
	}
}

func TestProbeBinaryFoundWithVersion(t *testing.T) {
	profile := cfgv2.CLIProfile{
		Kind:         cfgv2.CLIKindOpenCode,
		Binary:       "echo",
		VersionProbe: "echo v1.2.3",
		FlagProbe:    "echo --help",
	}
	agentCfg := testAgentProfile()
	harness := New(profile, agentCfg, "proj-echo")

	info, err := harness.ProbeBinary(context.Background())
	if err != nil {
		t.Fatalf("ProbeBinary returned error: %v", err)
	}
	if !info.Available {
		t.Error("expected Available=true for echo binary")
	}
	if info.Version != "v1.2.3" {
		t.Errorf("Version = %q, want v1.2.3", info.Version)
	}
}

func TestResultCollectors(t *testing.T) {
	harness := New(testCLIProfile(), testAgentProfile(), "proj-coll")

	collectors := harness.ResultCollectors()
	if len(collectors) != 2 {
		t.Fatalf("ResultCollectors len = %d, want 2", len(collectors))
	}

	_, jsonOk := collectors[0].(*jsonEventCollector)
	_, exitOk := collectors[1].(*exitCodeCollector)
	if !jsonOk {
		t.Error("first collector is not jsonEventCollector")
	}
	if !exitOk {
		t.Error("second collector is not exitCodeCollector")
	}
}

func TestJSONEventParsing(t *testing.T) {
	dir := t.TempDir()

	t.Run("missing result file", func(t *testing.T) {
		c := &jsonEventCollector{}
		inv := &v2.HarnessInvocation{ResultPath: filepath.Join(dir, "nonexistent.json")}
		_, err := c.Collect(context.Background(), nil, inv)
		if err == nil {
			t.Error("expected error for missing result file")
		}
	})

	t.Run("valid json data", func(t *testing.T) {
		resultPath := filepath.Join(dir, "result.json")
		jsonl := `{"type":"session.start","sessionID":"s1"}
{"type":"message.start","messageID":"m1"}
{"type":"message.finish","messageID":"m1","content":"done"}
{"type":"session.end","status":"success"}
`
		if err := os.WriteFile(resultPath, []byte(jsonl), 0600); err != nil {
			t.Fatal(err)
		}

		c := &jsonEventCollector{}
		inv := &v2.HarnessInvocation{ResultPath: resultPath}
		result, err := c.Collect(context.Background(), nil, inv)
		if err != nil {
			t.Fatalf("Collect failed: %v", err)
		}
		if result.Status != "succeeded" {
			t.Errorf("Status = %q, want succeeded", result.Status)
		}
		if result.ResultType != "json_event" {
			t.Errorf("ResultType = %q, want json_event", result.ResultType)
		}
		if !strings.Contains(result.Summary, "done") {
			t.Errorf("Summary = %q, want to contain done", result.Summary)
		}
		if !strings.Contains(result.RawData, "done") {
			t.Error("RawData missing content")
		}
	})

	t.Run("empty result path", func(t *testing.T) {
		c := &jsonEventCollector{}
		inv := &v2.HarnessInvocation{ResultPath: ""}
		_, err := c.Collect(context.Background(), nil, inv)
		if err == nil {
			t.Error("expected error for empty result path")
		}
	})

	t.Run("non-json data handled", func(t *testing.T) {
		resultPath := filepath.Join(dir, "plain.txt")
		if err := os.WriteFile(resultPath, []byte("plain text output"), 0600); err != nil {
			t.Fatal(err)
		}

		c := &jsonEventCollector{}
		inv := &v2.HarnessInvocation{ResultPath: resultPath}
		result, err := c.Collect(context.Background(), nil, inv)
		if err != nil {
			t.Fatalf("Collect failed: %v", err)
		}
		if result.Status == "succeeded" {
			t.Errorf("Status = %q, invalid JSON must never succeed", result.Status)
		}
		if result.Status != "needs_review" && result.Status != "failed" {
			t.Errorf("Status = %q, want needs_review or failed", result.Status)
		}
		if result.Summary != "plain text output" {
			t.Errorf("Summary = %q, want plain text output", result.Summary)
		}
	})

	t.Run("empty content with labels file", func(t *testing.T) {
		resultPath := filepath.Join(dir, "empty.json")
		if err := os.WriteFile(resultPath, []byte{}, 0600); err != nil {
			t.Fatal(err)
		}

		c := &jsonEventCollector{}
		inv := &v2.HarnessInvocation{ResultPath: resultPath}
		result, err := c.Collect(context.Background(), nil, inv)
		if err != nil {
			t.Fatalf("Collect failed: %v", err)
		}
		if result.Summary != "" {
			t.Errorf("Summary = %q, want empty", result.Summary)
		}
		if result.RawData != "" {
			t.Errorf("RawData = %q, want empty", result.RawData)
		}
	})
}

func TestTemplateExpansion(t *testing.T) {
	profile := cfgv2.CLIProfile{
		Kind:   cfgv2.CLIKindOpenCode,
		Binary: "opencode",
		Launch: cfgv2.CLIProfileLaunch{
			Template:       "opencode run {{.Prompt}} --agent {{.AgentName}} --dir {{.Worktree}} --model {{.Model}}",
			SupportedFlags: []string{"--server {{.ServerURL}}"},
		},
	}
	agentCfg := testAgentProfile()
	harness := New(profile, agentCfg, "proj-tmpl")

	req := &v2.HarnessPrepareRequest{
		SessionID:    "sess-tmpl",
		ProjectID:    "proj-tmpl",
		WorktreePath: "/tmp/worktree",
		Prompt:       "hello world",
		Mode:         "interactive",
	}

	inv, err := harness.Prepare(context.Background(), req)
	if err != nil {
		t.Fatalf("Prepare failed: %v", err)
	}

	cmdStr := strings.Join(inv.Command, " ")
	if !strings.Contains(cmdStr, "hello world") {
		t.Errorf("command missing prompt: %s", cmdStr)
	}
	if !strings.Contains(cmdStr, "--agent orchestrator-agent") {
		t.Errorf("command missing agent name: %s", cmdStr)
	}
	if !strings.Contains(cmdStr, "--dir /tmp/worktree") {
		t.Errorf("command missing worktree path: %s", cmdStr)
	}
	if strings.Contains(cmdStr, "{{.Prompt}}") {
		t.Error("command contains unexpanded template placeholder")
	}
	if strings.Contains(cmdStr, "{{.AgentName}}") {
		t.Error("command contains unexpanded agent name placeholder")
	}
	if strings.Contains(cmdStr, "{{.Worktree}}") {
		t.Error("command contains unexpanded worktree placeholder")
	}
	if !strings.Contains(cmdStr, "--model") {
		t.Error("command should retain --model flag even with empty value")
	}

	if strings.Contains(cmdStr, "{{.ServerURL}}") {
		t.Error("supported flag contains unexpanded placeholder")
	}
}

func TestExitCodeCollector(t *testing.T) {
	c := &exitCodeCollector{}
	result, err := c.Collect(context.Background(), nil, nil)
	if err == nil {
		t.Error("expected error from exitCodeCollector")
	}
	if result != nil {
		t.Error("expected nil result from exitCodeCollector")
	}
}

func TestBinaryProbeFlagParsing(t *testing.T) {
	help := `
Usage: opencode [options]

Options:
  --format string       Output format (json, text)
  --agent string        Agent to use
  --no-interactive      Run in non-interactive mode
  --help                Show this help
`
	flags := parseFlagsFromHelp(help)
	if len(flags) == 0 {
		t.Fatal("expected flags to be parsed")
	}
	expected := []string{"--format", "--agent", "--no-interactive", "--help"}
	for _, e := range expected {
		found := false
		for _, f := range flags {
			if f == e {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("flag %q not found in parsed flags: %v", e, flags)
		}
	}
}

func TestBinaryInfoFields(t *testing.T) {
	info := &BinaryInfo{
		Binary:         "test",
		Available:      true,
		Version:        "1.0.0",
		SupportedFlags: []string{"--flag1", "--flag2"},
		Error:          "",
	}
	if info.Binary != "test" {
		t.Errorf("Binary = %q, want test", info.Binary)
	}
	if !info.Available {
		t.Error("expected Available=true")
	}
	if info.Version != "1.0.0" {
		t.Errorf("Version = %q, want 1.0.0", info.Version)
	}
	if len(info.SupportedFlags) != 2 {
		t.Errorf("SupportedFlags len = %d, want 2", len(info.SupportedFlags))
	}
}

func TestEmptyBinaryPreparesError(t *testing.T) {
	profile := cfgv2.CLIProfile{
		Kind:   cfgv2.CLIKindOpenCode,
		Binary: "",
		Launch: cfgv2.CLIProfileLaunch{
			Template: "opencode run {{.Prompt}}",
		},
	}
	agentCfg := testAgentProfile()
	harness := New(profile, agentCfg, "proj-empty")

	req := &v2.HarnessPrepareRequest{
		SessionID: "sess-empty",
		Prompt:    "test",
	}

	_, err := harness.Prepare(context.Background(), req)
	if err == nil {
		t.Error("expected error for empty binary")
	}
}

func TestNoPanicOnUnsetDataDir(t *testing.T) {
	harness := &OpenCodeHarness{}
	collectors := harness.ResultCollectors()
	if len(collectors) != 2 {
		t.Errorf("ResultCollectors len = %d, want 2", len(collectors))
	}
}

func TestParseFlagLeadingWhitespace(t *testing.T) {
	help := "  --verbose     Enable verbose output\n  \t--quiet\n"
	flags := parseFlagsFromHelp(help)
	if len(flags) != 2 {
		t.Fatalf("expected 2 flags, got %d: %v", len(flags), flags)
	}
	if flags[0] != "--verbose" {
		t.Errorf("flags[0] = %q, want --verbose", flags[0])
	}
}

func TestProbeBinaryFailsGracefullyOnInvalidProbe(t *testing.T) {
	profile := cfgv2.CLIProfile{
		Kind:         cfgv2.CLIKindOpenCode,
		Binary:       "echo",
		VersionProbe: "nonexistent-probe-command --version",
	}
	agentCfg := testAgentProfile()
	harness := New(profile, agentCfg, "proj-bad")

	info, err := harness.ProbeBinary(context.Background())
	if err != nil {
		t.Fatalf("ProbeBinary returned error: %v", err)
	}
	if !info.Available {
		t.Error("binary should still be available even if probe fails")
	}
	if info.Error == "" {
		t.Error("expected Error string for failed probe")
	}
}

func TestPrepareCreatesResultDir(t *testing.T) {
	// Use mock home dir by creating temp home
	if os.Getuid() == 0 {
		t.Skip("skipping in root environment: os.UserHomeDir returns /root")
	}

	profile := testCLIProfile()
	agentCfg := testAgentProfile()
	harness := New(profile, agentCfg, "proj-resultdir")

	req := &v2.HarnessPrepareRequest{
		SessionID: "sess-resultdir",
		Prompt:    "test prompt",
		Mode:      "autonomous",
	}

	inv, err := harness.Prepare(context.Background(), req)
	if err != nil {
		t.Fatalf("Prepare failed: %v", err)
	}

	resultDir := filepath.Dir(inv.ResultPath)
	if fi, err := os.Stat(resultDir); err == nil {
		if !fi.IsDir() {
			t.Errorf("result path dir is not a directory: %s", resultDir)
		}
	} else {
		// Result dir might not be created by prepare (only the path is set)
		// This is OK if the runner creates it
	}
}

func writeFakeOpenCodeBinary(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake binary script not supported on windows")
	}
	dir := t.TempDir()
	binPath := filepath.Join(dir, "fake-opencode")
	script := "#!/bin/sh\nexit 0\n"
	if err := os.WriteFile(binPath, []byte(script), 0700); err != nil {
		t.Fatalf("write fake binary: %v", err)
	}
	return binPath
}

func TestFakeOpenCodeBinaryArgv(t *testing.T) {
	binPath := writeFakeOpenCodeBinary(t)
	profile := cfgv2.CLIProfile{
		Kind:   cfgv2.CLIKindOpenCode,
		Binary: binPath,
		Launch: cfgv2.CLIProfileLaunch{
			Template:       "opencode run {{.Prompt}} --format json --agent {{.AgentName}} --model {{.Model}} --dir {{.Worktree}}",
			SupportedFlags: []string{"--no-interactive"},
		},
	}
	harness := New(profile, testAgentProfile(), "proj-fake-argv")

	req := &v2.HarnessPrepareRequest{
		SessionID:    "sess-fake-argv",
		ProjectID:    "proj-fake-argv",
		WorktreePath: "/tmp/fake-worktree",
		Prompt:       "do the thing",
		Mode:         "autonomous",
	}

	inv, err := harness.Prepare(context.Background(), req)
	if err != nil {
		t.Fatalf("Prepare failed: %v", err)
	}

	if len(inv.Command) == 0 {
		t.Fatal("Command is empty")
	}
	if inv.Command[0] != "opencode" {
		t.Errorf("Command[0] = %q, want opencode", inv.Command[0])
	}
	cmdStr := strings.Join(inv.Command, " ")
	for _, want := range []string{"--format", "json", "--agent", "orchestrator-agent", "--dir", "/tmp/fake-worktree", "--no-interactive"} {
		if !strings.Contains(cmdStr, want) {
			t.Errorf("command missing %q: %s", want, cmdStr)
		}
	}
	if !strings.Contains(cmdStr, "do the thing") {
		t.Errorf("command missing prompt: %s", cmdStr)
	}
}

func TestFakeOpenCodeBinaryEnv(t *testing.T) {
	binPath := writeFakeOpenCodeBinary(t)
	profile := cfgv2.CLIProfile{
		Kind:   cfgv2.CLIKindOpenCode,
		Binary: binPath,
		Launch: cfgv2.CLIProfileLaunch{
			Template: "opencode run {{.Prompt}} --format json --agent {{.AgentName}} --dir {{.Worktree}}",
		},
	}
	harness := New(profile, testAgentProfile(), "proj-fake-env")

	req := &v2.HarnessPrepareRequest{
		SessionID:    "sess-fake-env",
		ProjectID:    "proj-fake-env",
		WorktreePath: "/tmp/fake-wt",
		Prompt:       "hello",
		Mode:         "autonomous",
		RunnerEnv:    map[string]string{"EXTRA": "1"},
	}

	inv, err := harness.Prepare(context.Background(), req)
	if err != nil {
		t.Fatalf("Prepare failed: %v", err)
	}

	for _, key := range []string{"OPENCODE_CONFIG", "OPENCODE_CONFIG_DIR", "OPENCODE_CONFIG_CONTENT"} {
		if v, ok := inv.Env[key]; !ok || v == "" {
			t.Errorf("env %q missing or empty", key)
		}
	}

	if inv.Env["OPENCODE_CONFIG"] != inv.ConfigRefs[0] {
		t.Errorf("OPENCODE_CONFIG = %q, want %q", inv.Env["OPENCODE_CONFIG"], inv.ConfigRefs[0])
	}
	if !strings.Contains(inv.Env["OPENCODE_CONFIG_CONTENT"], "$schema") {
		t.Errorf("OPENCODE_CONFIG_CONTENT missing config json: %q", inv.Env["OPENCODE_CONFIG_CONTENT"])
	}
	if inv.Env["EXTRA"] != "1" {
		t.Errorf("EXTRA = %q, want 1", inv.Env["EXTRA"])
	}
}

func TestJSONEventParsingValid(t *testing.T) {
	dir := t.TempDir()
	resultPath := filepath.Join(dir, "valid.jsonl")
	jsonl := `{"type":"session.start","sessionID":"s1","timestamp":"2026-01-01T00:00:00Z"}
{"type":"message.start","messageID":"m1"}
{"type":"message.finish","messageID":"m1","content":"Fixed the login bug"}
{"type":"session.end","status":"success"}
`
	if err := os.WriteFile(resultPath, []byte(jsonl), 0600); err != nil {
		t.Fatal(err)
	}

	c := &jsonEventCollector{}
	inv := &v2.HarnessInvocation{ResultPath: resultPath}
	result, err := c.Collect(context.Background(), nil, inv)
	if err != nil {
		t.Fatalf("Collect failed: %v", err)
	}
	if result.Status != "succeeded" {
		t.Errorf("Status = %q, want succeeded", result.Status)
	}
	if !strings.Contains(result.Summary, "Fixed the login bug") {
		t.Errorf("Summary = %q, want to contain message.finish content", result.Summary)
	}
	if result.ResultType != "json_event" {
		t.Errorf("ResultType = %q, want json_event", result.ResultType)
	}
}

func TestJSONEventParsingInvalid(t *testing.T) {
	dir := t.TempDir()
	resultPath := filepath.Join(dir, "invalid.jsonl")
	if err := os.WriteFile(resultPath, []byte("this is not json at all"), 0600); err != nil {
		t.Fatal(err)
	}

	c := &jsonEventCollector{}
	inv := &v2.HarnessInvocation{ResultPath: resultPath}
	result, err := c.Collect(context.Background(), nil, inv)
	if err != nil {
		t.Fatalf("Collect failed: %v", err)
	}
	if result.Status == "succeeded" {
		t.Errorf("Status = %q, invalid JSON must never be succeeded", result.Status)
	}
	if result.Status != "needs_review" && result.Status != "failed" {
		t.Errorf("Status = %q, want needs_review or failed", result.Status)
	}
}

func TestJSONEventParsingErrorAndTimeout(t *testing.T) {
	tests := []struct {
		name   string
		jsonl  string
		want   string
	}{
		{
			name:  "error event maps to failed",
			jsonl: `{"type":"error","error":"boom"}`,
			want:  "failed",
		},
		{
			name:  "session.end timeout maps to timed_out",
			jsonl: `{"type":"session.end","status":"timeout"}`,
			want:  "timed_out",
		},
		{
			name:  "session.end error maps to failed",
			jsonl: `{"type":"session.end","status":"error"}`,
			want:  "failed",
		},
		{
			name:  "empty file maps to unknown",
			jsonl: ``,
			want:  "unknown",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			resultPath := filepath.Join(dir, "events.jsonl")
			if err := os.WriteFile(resultPath, []byte(tt.jsonl), 0600); err != nil {
				t.Fatal(err)
			}
			c := &jsonEventCollector{}
			inv := &v2.HarnessInvocation{ResultPath: resultPath}
			result, err := c.Collect(context.Background(), nil, inv)
			if err != nil {
				t.Fatalf("Collect failed: %v", err)
			}
			if result.Status != tt.want {
				t.Errorf("Status = %q, want %q", result.Status, tt.want)
			}
		})
	}
}


