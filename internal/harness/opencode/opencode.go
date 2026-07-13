package opencode

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	cfgv2 "github.com/rzv/agents-orchestrator/internal/config/v2"
	v2 "github.com/rzv/agents-orchestrator/internal/runner/v2"
)

var _ v2.AgentHarness = (*OpenCodeHarness)(nil)

type OpenCodeHarness struct {
	profile     cfgv2.CLIProfile
	agentConfig cfgv2.AgentProfileConfig
	projectID   string
	dataDir     string
}

func New(profile cfgv2.CLIProfile, agentConfig cfgv2.AgentProfileConfig, projectID string) *OpenCodeHarness {
	return &OpenCodeHarness{
		profile:     profile,
		agentConfig: agentConfig,
		projectID:   projectID,
	}
}

func (h *OpenCodeHarness) Prepare(ctx context.Context, req *v2.HarnessPrepareRequest) (*v2.HarnessInvocation, error) {
	if h.profile.Binary == "" {
		return nil, fmt.Errorf("opencode binary not configured")
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("home dir: %w", err)
	}
	h.dataDir = filepath.Join(home, ".agents", "projects", h.projectID)

	configDir := filepath.Join(h.dataDir, "opencode-configs", req.SessionID)
	if err := os.MkdirAll(configDir, 0700); err != nil {
		return nil, fmt.Errorf("create opencode config dir: %w", err)
	}

	agentsDir := filepath.Join(configDir, ".opencode", "agents")
	if err := os.MkdirAll(agentsDir, 0700); err != nil {
		return nil, fmt.Errorf("create .opencode/agents dir: %w", err)
	}

	opencodeConfig := map[string]interface{}{
		"$schema": "https://opencode.ai/config.json",
		"agent": map[string]interface{}{
			"orchestrator-agent": map[string]interface{}{
				"mode":       req.Mode,
				"prompt":     req.Prompt,
				"permission": h.mapPermissions(),
			},
		},
	}

	opencodeJSON, err := json.MarshalIndent(opencodeConfig, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal opencode config: %w", err)
	}
	opencodePath := filepath.Join(configDir, "opencode.json")
	if err := os.WriteFile(opencodePath, opencodeJSON, 0600); err != nil {
		return nil, fmt.Errorf("write opencode config: %w", err)
	}

	agentMD := fmt.Sprintf(`---
name: orchestrator-agent
mode: %s
---
%s
`, req.Mode, req.Prompt)

	agentMDPath := filepath.Join(agentsDir, "orchestrator-agent.md")
	if err := os.WriteFile(agentMDPath, []byte(agentMD), 0600); err != nil {
		return nil, fmt.Errorf("write agent markdown: %w", err)
	}

	binary := h.profile.Binary
	if binary == "" {
		binary = "opencode"
	}

	cmdTemplate := h.profile.Launch.Template
	if cmdTemplate == "" {
		cmdTemplate = "opencode run {{.Prompt}} --format json --agent {{.AgentName}} --model {{.Model}} --dir {{.Worktree}}"
	}

	expanded := strings.NewReplacer(
		"{{.Prompt}}", req.Prompt,
		"{{.AgentName}}", "orchestrator-agent",
		"{{.Model}}", "",
		"{{.Worktree}}", req.WorktreePath,
		"{{.ServerURL}}", "",
	).Replace(cmdTemplate)

	args := strings.Fields(expanded)

	for _, flag := range h.profile.Launch.SupportedFlags {
		expandedFlag := strings.NewReplacer(
			"{{.AgentName}}", "orchestrator-agent",
			"{{.Model}}", "",
			"{{.Worktree}}", req.WorktreePath,
			"{{.Prompt}}", req.Prompt,
			"{{.ServerURL}}", "",
		).Replace(flag)
		if expandedFlag != "" && expandedFlag != "--" {
			alreadyPresent := false
			for _, a := range args {
				if a == expandedFlag {
					alreadyPresent = true
					break
				}
			}
			if !alreadyPresent {
				args = append(args, expandedFlag)
			}
		}
	}

	env := map[string]string{
		"OPENCODE_CONFIG":         opencodePath,
		"OPENCODE_CONFIG_DIR":     configDir,
		"OPENCODE_CONFIG_CONTENT": string(opencodeJSON),
	}

	for k, v := range req.RunnerEnv {
		env[k] = v
	}

	configHash := sha256.Sum256(opencodeJSON)
	agentHash := sha256.Sum256([]byte(agentMD))

	resultPath := filepath.Join(h.dataDir, "results", req.SessionID+".json")

	return &v2.HarnessInvocation{
		Command:      args,
		Env:          env,
		Workdir:      req.WorktreePath,
		ResultPath:   resultPath,
		ConfigRefs:   []string{opencodePath, agentMDPath},
		ConfigHashes: []string{hex.EncodeToString(configHash[:]), hex.EncodeToString(agentHash[:])},
	}, nil
}

func (h *OpenCodeHarness) ResultCollectors() []v2.ResultCollector {
	return []v2.ResultCollector{
		&jsonEventCollector{},
		&exitCodeCollector{},
	}
}

func (h *OpenCodeHarness) mapPermissions() map[string]string {
	perms := make(map[string]string)
	for _, p := range h.agentConfig.Permissions {
		if parts := strings.SplitN(p, ":", 2); len(parts) == 2 {
			perms[parts[0]] = parts[1]
			continue
		}
		switch {
		case p == "bash":
			perms["bash"] = "ask"
		case p == "write":
			perms["write"] = "allow"
		case p == "read":
			perms["read"] = "allow"
		default:
			perms[p] = "ask"
		}
	}
	if len(perms) == 0 {
		perms["read"] = "allow"
		perms["bash"] = "ask"
	}
	return perms
}

func (h *OpenCodeHarness) ProbeBinary(ctx context.Context) (*BinaryInfo, error) {
	binary := h.profile.Binary
	if binary == "" {
		binary = "opencode"
	}
	info := &BinaryInfo{Binary: binary}

	if _, err := exec.LookPath(binary); err != nil {
		info.Available = false
		info.Error = fmt.Sprintf("binary %q not found: %v", binary, err)
		return info, nil
	}
	info.Available = true

	if h.profile.VersionProbe != "" {
		args := strings.Fields(h.profile.VersionProbe)
		cmd := exec.CommandContext(ctx, args[0], args[1:]...)
		out, err := cmd.Output()
		if err != nil {
			info.Error = fmt.Sprintf("version probe failed: %v", err)
		} else {
			info.Version = strings.TrimSpace(string(out))
		}
	}

	if h.profile.FlagProbe != "" {
		args := strings.Fields(h.profile.FlagProbe)
		cmd := exec.CommandContext(ctx, args[0], args[1:]...)
		out, err := cmd.Output()
		if err == nil {
			info.SupportedFlags = parseFlagsFromHelp(string(out))
		}
	}

	return info, nil
}

type BinaryInfo struct {
	Binary         string   `json:"binary"`
	Available      bool     `json:"available"`
	Version        string   `json:"version,omitempty"`
	SupportedFlags []string `json:"supported_flags,omitempty"`
	Error          string   `json:"error,omitempty"`
}

func parseFlagsFromHelp(help string) []string {
	var flags []string
	for _, line := range strings.Split(help, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "--") {
			parts := strings.Fields(line)
			if len(parts) > 0 {
				flags = append(flags, parts[0])
			}
		}
	}
	return flags
}

type exitCodeCollector struct{}

func (c *exitCodeCollector) Collect(ctx context.Context, session *v2.Session, inv *v2.HarnessInvocation) (*v2.SessionResultData, error) {
	return nil, fmt.Errorf("exit code collected at runner level")
}

type jsonEventCollector struct{}

func (c *jsonEventCollector) Collect(ctx context.Context, session *v2.Session, inv *v2.HarnessInvocation) (*v2.SessionResultData, error) {
	if inv.ResultPath == "" {
		return nil, fmt.Errorf("no result path configured")
	}
	data, err := os.ReadFile(inv.ResultPath)
	if err != nil {
		return nil, fmt.Errorf("read result file: %w", err)
	}

	raw := string(data)
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return &v2.SessionResultData{
			Status:     "unknown",
			ResultType: "json_event",
			RawData:    raw,
		}, nil
	}

	status := "unknown"
	summary := ""
	var artifacts []string

	for _, line := range strings.Split(trimmed, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var event map[string]interface{}
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			return &v2.SessionResultData{
				Status:     "needs_review",
				Summary:    trimmed,
				ResultType: "json_event",
				RawData:    raw,
			}, nil
		}
		eventType, _ := event["type"].(string)
		switch eventType {
		case "session.end":
			if s, ok := event["status"].(string); ok && s != "" {
				status = mapOpenCodeStatus(s)
			}
		case "error":
			status = "failed"
			if msg, ok := event["error"].(string); ok && msg != "" {
				summary = msg
			} else if msg, ok := event["message"].(string); ok && msg != "" {
				summary = msg
			}
		case "message.finish":
			if content, ok := event["content"].(string); ok && content != "" {
				summary = content
			} else if text, ok := event["text"].(string); ok && text != "" {
				summary = text
			} else if s, ok := event["summary"].(string); ok && s != "" {
				summary = s
			}
		}
		if arts, ok := event["artifacts"].([]interface{}); ok {
			for _, a := range arts {
				switch v := a.(type) {
				case string:
					artifacts = append(artifacts, v)
				case map[string]interface{}:
					if p, ok := v["path"].(string); ok {
						artifacts = append(artifacts, p)
					}
				}
			}
		}
	}

	if summary == "" && len(artifacts) > 0 {
		summary = "artifacts: " + strings.Join(artifacts, ", ")
	}

	return &v2.SessionResultData{
		Status:     status,
		Summary:    summary,
		ResultType: "json_event",
		RawData:    raw,
	}, nil
}

func mapOpenCodeStatus(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "success", "succeeded", "ok", "completed":
		return "succeeded"
	case "error", "failed", "failure":
		return "failed"
	case "timeout", "timed_out", "timedout":
		return "timed_out"
	default:
		return s
	}
}
