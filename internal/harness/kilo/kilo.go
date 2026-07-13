package kilo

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

const promptFileThreshold = 1000

type KiloHarness struct {
	profile     cfgv2.CLIProfile
	agentConfig cfgv2.AgentProfileConfig
	projectID   string
	dataDir     string
	binaryInfo  *BinaryInfo
}

func New(profile cfgv2.CLIProfile, agentConfig cfgv2.AgentProfileConfig, projectID string) *KiloHarness {
	return &KiloHarness{
		profile:     profile,
		agentConfig: agentConfig,
		projectID:   projectID,
	}
}

func (h *KiloHarness) Prepare(ctx context.Context, req *v2.HarnessPrepareRequest) (*v2.HarnessInvocation, error) {
	if h.profile.Binary == "" {
		return nil, fmt.Errorf("kilo binary not configured")
	}

	if h.binaryInfo == nil {
		info, err := h.ProbeBinary(ctx)
		if err != nil {
			info = &BinaryInfo{Binary: h.profile.Binary}
		}
		h.binaryInfo = info
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("home dir: %w", err)
	}
	h.dataDir = filepath.Join(home, ".agents", "projects", h.projectID)

	configDir := filepath.Join(h.dataDir, "kilo-configs", req.SessionID)
	if err := os.MkdirAll(configDir, 0700); err != nil {
		return nil, fmt.Errorf("create kilo config dir: %w", err)
	}

	kiloConfigPath := filepath.Join(configDir, "kilo.jsonc")
	agentDir := filepath.Join(configDir, ".kilo", "agent")
	if err := os.MkdirAll(agentDir, 0700); err != nil {
		return nil, fmt.Errorf("create .kilo/agent dir: %w", err)
	}

	prompt := req.Prompt
	promptFilePath := ""
	if len(prompt) > promptFileThreshold {
		promptFilePath = filepath.Join(configDir, "prompt.txt")
		if err := os.WriteFile(promptFilePath, []byte(prompt), 0600); err != nil {
			return nil, fmt.Errorf("write prompt file: %w", err)
		}
	}

	kiloConfig := map[string]interface{}{
		"$schema": "https://kilo.ai/config.json",
		"agent": map[string]interface{}{
			"orchestrator-agent": map[string]interface{}{
				"mode":       req.Mode,
				"prompt":     prompt,
				"permission": h.mapPermissions(),
			},
		},
	}

	if req.WorktreePath != "" {
		kiloConfig["agent"].(map[string]interface{})["orchestrator-agent"].(map[string]interface{})["dir"] = req.WorktreePath
	}

	kiloConfigJSON, err := json.MarshalIndent(kiloConfig, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal kilo config: %w", err)
	}
	if err := os.WriteFile(kiloConfigPath, kiloConfigJSON, 0600); err != nil {
		return nil, fmt.Errorf("write kilo config: %w", err)
	}

	agentMD := fmt.Sprintf(`---
name: orchestrator-agent
mode: %s
---
%s
`, req.Mode, prompt)

	agentMDPath := filepath.Join(agentDir, "orchestrator-agent.md")
	if err := os.WriteFile(agentMDPath, []byte(agentMD), 0600); err != nil {
		return nil, fmt.Errorf("write agent markdown: %w", err)
	}

	binary := h.profile.Binary

	var args []string
	if promptFilePath != "" {
		args = []string{binary, "run", "--prompt-file", promptFilePath}
	} else {
		args = []string{binary, "run", prompt}
	}

	filteredFlags := h.filterSupportedFlags(h.binaryInfo.SupportedFlags)
	for _, flag := range filteredFlags {
		expanded := strings.NewReplacer(
			"{{.AgentName}}", "orchestrator-agent",
			"{{.Model}}", "",
			"{{.Worktree}}", req.WorktreePath,
			"{{.Prompt}}", prompt,
		).Replace(flag)
		if expanded != "" && expanded != "--" {
			args = append(args, expanded)
		}
	}

	env := map[string]string{
		"KILO_CONFIG":         kiloConfigPath,
		"KILO_CONFIG_DIR":     configDir,
		"KILO_CONFIG_CONTENT": string(kiloConfigJSON),
	}

	for k, v := range req.RunnerEnv {
		env[k] = v
	}

	configHash := sha256.Sum256(kiloConfigJSON)
	agentHash := sha256.Sum256([]byte(agentMD))

	resultPath := filepath.Join(h.dataDir, "results", req.SessionID+".json")

	configRefs := []string{kiloConfigPath, agentMDPath}
	configHashes := []string{hex.EncodeToString(configHash[:]), hex.EncodeToString(agentHash[:])}
	if promptFilePath != "" {
		configRefs = append(configRefs, promptFilePath)
		promptHash := sha256.Sum256([]byte(prompt))
		configHashes = append(configHashes, hex.EncodeToString(promptHash[:]))
	}

	return &v2.HarnessInvocation{
		Command:      args,
		Env:          env,
		Workdir:      req.WorktreePath,
		ResultPath:   resultPath,
		ConfigRefs:   configRefs,
		ConfigHashes: configHashes,
	}, nil
}

func (h *KiloHarness) filterSupportedFlags(probedFlags []string) []string {
	configuredFlags := h.profile.Launch.SupportedFlags
	if len(probedFlags) == 0 {
		return configuredFlags
	}

	probedSet := make(map[string]bool, len(probedFlags))
	for _, f := range probedFlags {
		probedSet[f] = true
	}

	var filtered []string
	for _, flag := range configuredFlags {
		flagName := ExtractFlagName(flag)
		if probedSet[flagName] {
			filtered = append(filtered, flag)
		}
	}

	if len(filtered) == 0 {
		return configuredFlags
	}
	return filtered
}

func ExtractFlagName(flag string) string {
	parts := strings.Fields(flag)
	if len(parts) > 0 {
		return parts[0]
	}
	return flag
}

func StringsToJSON(items []string) string {
	b, err := json.Marshal(items)
	if err != nil {
		return "[]"
	}
	return string(b)
}

func (h *KiloHarness) ResultCollectors() []v2.ResultCollector {
	return []v2.ResultCollector{
		&exitCodeCollector{},
		&resultFileCollector{},
	}
}

func (h *KiloHarness) mapPermissions() map[string]string {
	perms := make(map[string]string)
	for _, p := range h.agentConfig.Permissions {
		parts := strings.SplitN(p, ":", 2)
		if len(parts) == 2 {
			perms[parts[0]] = parts[1]
		} else {
			switch p {
			case "bash":
				perms["bash"] = "ask"
			case "write":
				perms["write"] = "allow"
			case "read":
				perms["read"] = "allow"
			default:
				perms[p] = "ask"
			}
		}
	}
	if len(perms) == 0 {
		perms["read"] = "allow"
		perms["bash"] = "ask"
	}
	return perms
}

func (h *KiloHarness) ProbeBinary(ctx context.Context) (*BinaryInfo, error) {
	binary := h.profile.Binary
	if binary == "" {
		binary = "kilo"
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
			info.SupportedFlags = ParseFlagsFromHelp(string(out))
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

func ParseFlagsFromHelp(help string) []string {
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

type resultFileCollector struct{}

func (c *resultFileCollector) Collect(ctx context.Context, session *v2.Session, inv *v2.HarnessInvocation) (*v2.SessionResultData, error) {
	if inv.ResultPath == "" {
		return nil, fmt.Errorf("no result path configured")
	}
	data, err := os.ReadFile(inv.ResultPath)
	if err != nil {
		return nil, fmt.Errorf("read result file: %w", err)
	}
	return &v2.SessionResultData{
		Status:     "succeeded",
		Summary:    strings.TrimSpace(string(data)),
		ResultType: "file",
		RawData:    string(data),
	}, nil
}
