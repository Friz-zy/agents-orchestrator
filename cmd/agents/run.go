package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"

	"github.com/rzv/agents-orchestrator/internal/application"
	"github.com/rzv/agents-orchestrator/internal/bootstrap"
	"github.com/rzv/agents-orchestrator/internal/config/v1"
	"github.com/rzv/agents-orchestrator/internal/domain"
)

// runRun implements `agents run` (plans/006 Фаза 5): resolve the current
// directory to a project, auto-create the task, then launch through the same
// StartSession policy/snapshot/audit path as every other execution.
//
// Usage:
//
//	agents run <request> [--project ID] [--task ID] [--profile NAME]
//	           [--mode current|isolated] [--actor A]
//
// actorOrLocal mirrors application.actorOrLocal for CLI-side defaults.
func actorOrLocal(actor string) string {
	if strings.TrimSpace(actor) == "" {
		return "local"
	}
	return actor
}

func runRun(args []string, dataDir string) {
	request, fs := splitRunArgs(args)
	cfgContainer, err := bootstrap.New(bootstrap.Options{DataDir: dataDir})
	if err != nil {
		fatal("%v", err)
	}
	p1 := openPhase1(dataDir)
	defer p1.Store.Close()

	actor, _ := fs.get("actor")
	cfg, err := loadConfig(cfgContainer)
	if err != nil {
		fatal("%v", err)
	}
	profileFlag, _ := fs.get("profile")
	profileName, profile, err := resolveProfile(cfg, profileFlag)
	if err != nil {
		fatal("%v", err)
	}
	resolvedRunnerType := profile.Runner
	if resolvedRunnerType == "" {
		resolvedRunnerType = cfg.Runner.Type
	}
	if resolvedRunnerType != "shell" && resolvedRunnerType != "tmux" && resolvedRunnerType != "container" {
		fatal("run: resolved runner %q is not available on this node", resolvedRunnerType)
	}
	if profile.AgentType != "" && resolvedRunnerType != "shell" {
		fatal("run: agent profiles require the shell runner; agentapi owns its own PTY")
	}
	mode := canonicalExecutionMode(mustFlagOrEmpty(fs, "mode"))
	modeExplicit := mode != ""
	if fs.values["isolated"] == "true" && mode == "" {
		mode = string(domain.ExecutionModeIsolated)
		modeExplicit = true
	}
	if mode == "" {
		mode = canonicalExecutionMode(profile.Mode)
		if mode != "" {
			// A profile's mode is an operator-authored explicit choice. This is
			// important for non-Git cwd handling: it must never silently fall
			// back to current-directory execution.
			modeExplicit = true
		}
	}
	if profile.Interactive && mode == string(domain.ExecutionModeIsolated) {
		// Interactive tmux sessions keep their pane; isolated worktrees are
		// cleaned up on completion. The combination is rejected instead of
		// silently leaking a worktree.
		fatal("run: interactive profiles require --mode current (isolated worktrees are cleaned up on completion)")
	}

	continueMode := fs.values["continue"] == "true"
	if continueMode && mustFlagOrEmpty(fs, "task") != "" {
		fatal("run: --continue cannot be combined with --task")
	}
	if continueMode && profile.Interactive {
		fatal("run: --continue is not available for interactive tmux profiles")
	}
	if profile.Interactive && resolvedRunnerType != "tmux" {
		fatal("run: interactive profiles require the tmux runner")
	}

	toolMetadata := application.RunProfileToolMetadataForRunner(profileName, profile, domain.RunnerType(resolvedRunnerType))
	argv := append(append([]string(nil), profile.Command...), request)
	var agentAPIPort int
	if profile.AgentType != "" {
		agentAPIPort = freeLoopbackPort()
		composed, err := application.ComposeAgentAPIArgv(profile.AgentAPIPath, profile.AgentType, agentAPIPort, argv)
		if err != nil {
			fatal("run: %v", err)
		}
		argv = composed
		agentMetadata := application.AgentAPIToolMetadata(profile.AgentAPIVersion, profile.AgentType, agentAPIPort)
		for key, value := range toolMetadata {
			agentMetadata[key] = value
		}
		toolMetadata = agentMetadata
	}

	resolved, err := p1.Run.Resolve(context.Background(), application.FastRunInput{
		WorkingDir:      mustWorkingDir(),
		Request:         request,
		ProjectID:       domain.ID(mustFlagOrEmpty(fs, "project")),
		TaskID:          domain.ID(mustFlagOrEmpty(fs, "task")),
		Profile:         profileName,
		ProfileProvider: profile.Provider,
		ProfileModel:    profile.Model,
		Mode:            mode,
		ModeExplicit:    modeExplicit,
		Actor:           actor,
	})
	if err != nil {
		fatal("%v", err)
	}

	var continuationResult *application.ContinuationResult
	if continueMode {
		built, err := p1.Continuation.Build(context.Background(), application.BuildContinuationInput{
			ProjectID:   resolved.Project.ID,
			Global:      fs.values["global"] == "true",
			Actor:       actorOrLocal(actor),
			RequestText: request,
			TailLimit:   historyTailLimit(cfg),
		})
		if err != nil {
			fatal("%v", err)
		}
		continuationResult = &built
		// ADR-013 delivery contract: the prompt (bounded redacted history +
		// request) is the FINAL argv element.
		argv[len(argv)-1] = built.Prompt
	}

	if continuationResult != nil {
		fmt.Printf("history: %d bytes from %s (artifacts %d)\n",
			continuationResult.LogTailBytes, continuationResult.SourceSessionID, continuationResult.ArtifactCount)
	}
	secretsFlag, _ := fs.get("secret")
	started, err := p1.StartSession.Execute(context.Background(), application.StartSessionInput{
		TaskID:        resolved.Task.ID,
		Actor:         actorOrLocal(actor),
		Argv:          argv,
		Secrets:       secretBindings(secretsFlag),
		ExecutionMode: resolved.Mode,
		RunnerType:    resolvedRunnerType,
		Profile:       profileName,
		ResourceRef:   resolved.ResourceRef,
		ToolMetadata:  toolMetadata,
	})
	if err != nil {
		fatal("%v", err)
	}

	resolvedLine := fmt.Sprintf("run resolved: kind=%s workspace=%s mode=%s project=%s task=%s profile=%s", resolved.DiscoveryKind, resolved.WorkspaceKind, resolved.Mode, resolved.Project.ID, resolved.Task.ID, profileName)
	if profile.Provider != "" {
		resolvedLine += " provider=" + profile.Provider
	}
	if profile.Model != "" {
		resolvedLine += " model=" + profile.Model
	}
	fmt.Println(resolvedLine)
	if resolved.DynamicProj {
		fmt.Printf("  dynamic project resource: %s (%s)\n", resolved.Resource.ID, resolved.Resource.URI)
	}
	printSession(started.Session)
	fmt.Printf("  snapshot id: %s\n", started.Snapshot.ID)
	if started.Session.Status == domain.SessionStatusRunning && resolvedRunnerType == "tmux" {
		fmt.Printf("\nInteractive session is running. Attach with:\n")
		fmt.Printf("  agents session attach --data-dir %s --id %s\n", dataDir, started.Session.ID)
	}
	if continuationResult != nil {
		if err := p1.Continuation.Persist(context.Background(), *continuationResult, started.Session.ID); err != nil {
			fatal("run: persist history bundle: %v", err)
		}
	}
	if profile.AgentType != "" && agentAPIPort > 0 {
		fmt.Printf("  agentapi (%s %s): http://127.0.0.1:%d  attach: agentapi attach --url localhost:%d\n",
			profile.AgentType, profile.AgentAPIVersion, agentAPIPort, agentAPIPort)
	}
}

// historyTailLimit resolves the configured continuation tail size with the
// domain default and hard cap.
func historyTailLimit(cfg v1.Config) int {
	if cfg.Run.HistoryTailLimit > 0 {
		return cfg.Run.HistoryTailLimit
	}
	return 16384 // domain.DefaultHistoryTailBytes
}

// freeLoopbackPort reserves an ephemeral loopback port for the external
// agentapi HTTP surface and releases it immediately before spawn (small
// TOCTOU window accepted for the single-user local model; documented in
// ADR-012).
func freeLoopbackPort() int {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fatal("run: allocate loopback port: %v", err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// mustWorkingDir returns the process working directory for discovery.
func mustWorkingDir() string {
	dir, err := currentWorkingDir()
	if err != nil {
		fatal("run: resolve working directory: %v", err)
	}
	return dir
}

// currentWorkingDir reads the kernel process cwd instead of trusting PWD, then
// resolves symlinks so project discovery persists the physical canonical path.
func currentWorkingDir() (string, error) {
	dir, err := os.Readlink("/proc/self/cwd")
	if err != nil {
		return "", fmt.Errorf("kernel working directory is unavailable")
	}
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
		return "", fmt.Errorf("working directory is not canonical")
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", fmt.Errorf("working directory cannot be resolved")
	}
	resolved = filepath.Clean(resolved)
	if !filepath.IsAbs(resolved) {
		return "", fmt.Errorf("working directory is not absolute")
	}
	return resolved, nil
}

// loadConfig re-reads the validated config for fast-run profile resolution.
// Open already validated it; decoding again keeps bootstrap stateless here.
func loadConfig(container *bootstrap.Container) (v1.Config, error) {
	raw, err := container.DataDir.ReadConfig(context.Background())
	if err != nil {
		return v1.Config{}, fmt.Errorf("run: read config: %w", err)
	}
	cfg, err := v1.DecodeYAMLStrict(raw)
	if err != nil {
		return v1.Config{}, fmt.Errorf("run: decode config: %w", err)
	}
	return cfg, nil
}

// resolveProfile picks a profile by explicit name, then default_profile, and
// finally falls back to the single interactive-capable profile when exactly
// one exists (ROADMAP Fast Run step 7: default agents run to an interactive-
// capable adapter). Ambiguity fails closed with the candidate list.
func resolveProfile(cfg v1.Config, explicit string) (string, v1.RunProfile, error) {
	resolved, err := application.ResolveRunProfile(cfg, explicit)
	if err != nil {
		return "", v1.RunProfile{}, err
	}
	return resolved.Name, resolved.Profile, nil
}

// splitRunArgs separates known flags from the positional request. The request
// starts at the first bare argument; everything after it is request text.
func splitRunArgs(args []string) (string, *flagSet) {
	fs := &flagSet{values: map[string]string{}}
	known := map[string]bool{
		"project": true, "task": true, "profile": true,
		"mode": true, "actor": true, "isolated": true, "secret": true,
		"continue": true, "global": true,
	}
	var words []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !strings.HasPrefix(arg, "--") {
			words = append(words, args[i:]...)
			break
		}
		key := strings.TrimPrefix(arg, "--")
		if eq := strings.IndexByte(key, '='); eq >= 0 {
			fs.values[key[:eq]] = key[eq+1:]
			continue
		}
		if known[key] && i+1 < len(args) && !strings.HasPrefix(args[i+1], "--") {
			fs.values[key] = args[i+1]
			i++
			continue
		}
		fs.values[key] = "true"
	}
	request := strings.Join(words, " ")
	if strings.TrimSpace(request) == "" && fs.values["task"] == "" {
		fatal("usage: agents run <request> [--project ID] [--task ID] [--profile NAME] [--mode current|isolated]")
	}
	return request, fs
}
