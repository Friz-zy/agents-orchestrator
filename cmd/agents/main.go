// Command agents is the single binary entry point for the execution control
// plane (ADR-010). CLI handlers route exclusively through application use cases.
//
// The CLI is the only transport until Phase 4. `agents serve` (HTTP adapter) is
// a Phase-4 deferral. The approval noun is singular: `agents approval …`.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/rzv/agents-orchestrator/internal/bootstrap"
	"github.com/rzv/agents-orchestrator/internal/config/v1"
)

const usage = `agents — execution control plane (Phase 3)

Usage:
  agents init                       initialize data directory, key material, and config
  agents config validate            validate the config YAML and its JSON representation
  agents schema-gen                 print the generated JSON Schema for v1 config to stdout
  agents version                    print the version

  agents project register           register a project with one canonical resource
  agents task create                create a durable work item (triage)
  agents task transition            transition a task's status
  agents task get                   show a task
	 agents session start              provision and run a configured local session
	                                   --mode current|isolated (default isolated; ADR-011)
	agents session cancel             cancel a session (queued|… -> canceled)
	agents session retry              retry a terminal session as a new attempt
	agents session get                show a session
	agents session logs               read redacted durable session logs
	agents session attach             attach local terminal to a running tmux session
 	agents approval list|show|approve|reject|feedback manage local approval gates
 	agents artifact list              list collected redacted artifact metadata
 	agents vault put|rotate           store/rotate a project secret (value on stdin)
 	agents vault list                 list a project's secret references
  agents run <request>              fast-run: resolve canonical cwd (Git or non-Git) and launch
                                    the configured profile/worktree flow (plans/006)
 	agents proxy providers            provider registry credential states (no secrets)
 	agents proxy keys issue|list|revoke
 	agents proxy usage                recent gateway usage records (admin view)
 	agents proxy mcp list             registered MCP servers (allowlist view)
 	                                  gateway client API keys (verifier-only storage;
 	                                  plaintext shown once at issue time)
   agents audit read                 read the audit trail (--project PID scopes it;
	                                   omit for the node-wide ledger)
  agents serve                      start the HTTP API server (Phase 4)

Flags:
  --data-dir <path>                 override the data directory (default: $%s or ~/.agents)

Phase 4 scope: local shell/tmux execution, approvals, redacted artifacts, local attach, and HTTP API.
Deferred: terminal WebSocket (requires capability-reviewed library), multi-user OIDC/RBAC.
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintf(os.Stderr, usage, bootstrap.EnvDataDir)
		os.Exit(2)
	}

	dataDir := ""
	// Parse global flags that may appear before or after the subcommand value.
	args := os.Args[1:]
	args, dataDir = extractDataDir(args)

	cmd := args[0]
	rest := args[1:]

	switch cmd {
	case "init":
		runInit(dataDir)
	case "config":
		runConfig(rest, dataDir)
	case "schema-gen":
		runSchemaGen()
	case "project":
		runProject(rest, dataDir)
	case "task":
		runTask(rest, dataDir)
	case "session":
		runSession(rest, dataDir)
	case "audit":
		runAudit(rest, dataDir)
	case "approval":
		runApproval(rest, dataDir)
	case "artifact":
		runArtifact(rest, dataDir)
	case "run":
		runRun(rest, dataDir)
	case "proxy":
		runProxy(rest, dataDir)
	case "vault":
		runVault(rest, dataDir)
	case "serve":
		runServe(rest, dataDir)
	case "version":
		fmt.Println("agents v1 (Phase 4)")
	case "-h", "--help", "help":
		fmt.Fprintf(os.Stdout, usage, bootstrap.EnvDataDir)
		os.Exit(0)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", cmd)
		fmt.Fprintf(os.Stderr, usage, bootstrap.EnvDataDir)
		os.Exit(2)
	}
}

// extractDataDir scans args for --data-dir and returns the remaining args and
// the value. This avoids pulling in a flag-parsing dependency for the
// subcommand dispatch.
func extractDataDir(args []string) ([]string, string) {
	dataDir := ""
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		if args[i] == "--data-dir" && i+1 < len(args) {
			dataDir = args[i+1]
			i++
			continue
		}
		if len(args[i]) > 12 && args[i][:12] == "--data-dir=" {
			dataDir = args[i][12:]
			continue
		}
		out = append(out, args[i])
	}
	return out, dataDir
}

func runInit(dataDir string) {
	fs := flag.NewFlagSet("init", flag.ExitOnError)
	_ = fs.Parse(nil)

	container, err := bootstrap.New(bootstrap.Options{DataDir: dataDir})
	if err != nil {
		fatal("init: %v", err)
	}

	result, err := container.Init.Execute(context.Background())
	if err != nil {
		fatal("%v", err)
	}

	fmt.Printf("Initialized execution control plane.\n\n")
	fmt.Printf("  data dir:  %s\n", result.DataDir)
	fmt.Printf("  config:    %s\n", result.ConfigPath)
	fmt.Printf("  key file:  %s  (0600)\n", result.KeyPath)
	fmt.Printf("  database:  %s\n", result.DBPath)
	fmt.Printf("\nNext: validate the config with: agents config validate --data-dir %s\n", result.DataDir)
}

func runConfig(args []string, dataDir string) {
	if len(args) < 1 {
		fatal("usage: agents config validate [--data-dir <path>]")
	}
	switch args[0] {
	case "validate":
		runConfigValidate(dataDir)
	default:
		fatal("unknown config subcommand %q; available: validate", args[0])
	}
}

func runConfigValidate(dataDir string) {
	container, err := bootstrap.New(bootstrap.Options{DataDir: dataDir})
	if err != nil {
		fatal("validate: %v", err)
	}

	if err := container.Validate.Execute(context.Background()); err != nil {
		fatal("config is invalid: %v", err)
	}

	fmt.Printf("config is valid: %s\n", container.DataDir.ConfigPath())
}

func runSchemaGen() {
	doc, err := v1.MarshalJSONSchema()
	if err != nil {
		fatal("schema-gen: %v", err)
	}
	os.Stdout.Write(doc)
	os.Stdout.Write([]byte("\n"))
}

func fatal(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}
