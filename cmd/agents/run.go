package main

import (
	"context"
	"fmt"
	"net"
	"os"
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
	profileName, _ := fs.get("profile")

	cfg, err := loadConfig(cfgContainer)
	if err != nil {
		fatal("%v", err)
	}
	profile, err := resolveProfile(cfg, profileName)
	if err != nil {
		fatal("%v", err)
	}
	if profile.Runner != cfg.Runner.Type {
		fatal("run: profile runner %q does not match the configured runner %q; per-profile runners are not available yet", profile.Runner, cfg.Runner.Type)
	}
	if profile.AgentType != "" && cfg.Runner.Type != "shell" {
		fatal("run: agent profiles require the shell runner; agentapi owns its own PTY")
	}
	mode := canonicalExecutionMode(mustFlagOrEmpty(fs, "mode"))
	if fs.values["isolated"] == "true" && mode == "" {
		mode = string(domain.ExecutionModeIsolated)
	}
	if mode == "" {
		mode = canonicalExecutionMode(profile.Mode)
	}
	if profile.Interactive && mode == string(domain.ExecutionModeIsolated) {
		// Interactive tmux sessions keep their pane; isolated worktrees are
		// cleaned up on completion. The combination is rejected instead of
		// silently leaking a worktree.
		fatal("run: interactive profiles require --mode current (isolated worktrees are cleaned up on completion)")
	}

	var toolMetadata map[string]string
	argv := append(append([]string(nil), profile.Command...), request)
	var agentAPIPort int
	if profile.AgentType != "" {
		agentAPIPort = freeLoopbackPort()
		composed, err := application.ComposeAgentAPIArgv(profile.AgentAPIPath, profile.AgentType, agentAPIPort, argv)
		if err != nil {
			fatal("run: %v", err)
		}
		argv = composed
		toolMetadata = application.AgentAPIToolMetadata(profile.AgentAPIVersion, profile.AgentType, agentAPIPort)
	}

	resolved, err := p1.Run.Resolve(context.Background(), application.FastRunInput{
		WorkingDir: mustWorkingDir(),
		Request:    request,
		ProjectID:  domain.ID(mustFlagOrEmpty(fs, "project")),
		TaskID:     domain.ID(mustFlagOrEmpty(fs, "task")),
		Profile:    profileName,
		Mode:       mode,
		Actor:      actor,
	})
	if err != nil {
		fatal("%v", err)
	}

	secretsFlag, _ := fs.get("secret")
	started, err := p1.StartSession.Execute(context.Background(), application.StartSessionInput{
		TaskID:        resolved.Task.ID,
		Actor:         actorOrLocal(actor),
		Argv:          argv,
		Secrets:       secretBindings(secretsFlag),
		ExecutionMode: mode,
		ToolMetadata:  toolMetadata,
	})
	if err != nil {
		fatal("%v", err)
	}

	fmt.Printf("run resolved: kind=%s project=%s task=%s\n", resolved.DiscoveryKind, resolved.Project.ID, resolved.Task.ID)
	if resolved.DynamicProj {
		fmt.Printf("  dynamic project resource: %s (%s)\n", resolved.Resource.ID, resolved.Resource.URI)
	}
	printSession(started.Session)
	fmt.Printf("  snapshot id: %s\n", started.Snapshot.ID)
	if started.Session.Status == domain.SessionStatusRunning && profile.Runner == "tmux" {
		fmt.Printf("\nInteractive session is running. Attach with:\n")
		fmt.Printf("  agents session attach --data-dir %s --id %s\n", dataDir, started.Session.ID)
	}
	if profile.AgentType != "" && agentAPIPort > 0 {
		fmt.Printf("  agentapi (%s %s): http://127.0.0.1:%d  attach: agentapi attach --url localhost:%d\n",
			profile.AgentType, profile.AgentAPIVersion, agentAPIPort, agentAPIPort)
	}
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
	dir, err := os.Getwd()
	if err != nil {
		fatal("run: resolve working directory: %v", err)
	}
	return dir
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

func resolveProfile(cfg v1.Config, explicit string) (v1.RunProfile, error) {
	name := strings.TrimSpace(explicit)
	if name == "" {
		name = strings.TrimSpace(cfg.Run.DefaultProfile)
	}
	if name == "" {
		return v1.RunProfile{}, fmt.Errorf("run: no execution profile configured; add run.profiles and run.default_profile to config.yaml or pass --profile")
	}
	profile, ok := cfg.Run.Profiles[name]
	if !ok {
		return v1.RunProfile{}, fmt.Errorf("run: profile %q is not defined in config.yaml", name)
	}
	return profile, nil
}

// splitRunArgs separates known flags from the positional request. The request
// starts at the first bare argument; everything after it is request text.
func splitRunArgs(args []string) (string, *flagSet) {
	fs := &flagSet{values: map[string]string{}}
	known := map[string]bool{
		"project": true, "task": true, "profile": true,
		"mode": true, "actor": true, "isolated": true, "secret": true,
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
