package application

import (
	"reflect"
	"strings"
	"testing"

	"github.com/rzv/agents-orchestrator/internal/domain"
)

func TestComposeAgentAPIArgv(t *testing.T) {
	argv, err := ComposeAgentAPIArgv("", "claude", 3284, []string{"claude", "--flag"})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	want := []string{"agentapi", "server", "--port", "3284", "--type", "claude", "--", "claude", "--flag"}
	if !reflect.DeepEqual(argv, want) {
		t.Fatalf("argv = %v, want %v", argv, want)
	}
	separatorIndex := -1
	separatorCount := 0
	for i, arg := range argv {
		if arg == "--" {
			separatorIndex = i
			separatorCount++
		}
	}
	if separatorCount != 1 || separatorIndex != 6 {
		t.Fatalf("separator count/index = %d/%d, want 1/6", separatorCount, separatorIndex)
	}

	if _, err := ComposeAgentAPIArgv("/opt/agentapi", "custom", 1, []string{"/bin/fake"}); err != nil {
		t.Fatalf("custom compose: %v", err)
	}

	bad := []struct {
		name       string
		binary     string
		agentType  string
		port       int
		agentArgv  []string
		wantSubstr string
	}{
		{"unknown type", "", "skynet", 1, []string{"x"}, "unknown agent type"},
		{"port low", "", "codex", 0, []string{"x"}, "out of range"},
		{"port high", "", "codex", 70000, []string{"x"}, "out of range"},
		{"empty agent", "", "codex", 5, nil, "agent command is required"},
		{"nul in binary", "a\x00b", "codex", 5, []string{"x"}, "NUL"},
		{"nul in argv", "", "codex", 5, []string{"ok", "bad\x00"}, "NUL"},
	}
	for _, c := range bad {
		if _, err := ComposeAgentAPIArgv(c.binary, c.agentType, c.port, c.agentArgv); err == nil || !strings.Contains(err.Error(), c.wantSubstr) {
			t.Fatalf("%s: got %v, want error containing %q", c.name, err, c.wantSubstr)
		}
	}
}

func TestAgentAPIToolMetadataShape(t *testing.T) {
	meta := AgentAPIToolMetadata("v9.9.9-test", "custom", 45678)
	if meta[domain.ToolMetadataTool] != "coder/agentapi" ||
		meta[domain.ToolMetadataVersion] != "v9.9.9-test" ||
		meta[domain.ToolMetadataAgent] != "custom" ||
		meta[domain.ToolMetadataPort] != "45678" {
		t.Fatalf("metadata wrong: %+v", meta)
	}
	for key, value := range meta {
		if strings.ContainsAny(key+value, "\x00") {
			t.Fatalf("metadata contains NUL: %s=%s", key, value)
		}
	}
}
