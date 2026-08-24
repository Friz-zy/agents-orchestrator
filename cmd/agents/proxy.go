package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/rzv/agents-orchestrator/internal/application"
)

// runProxy exposes the provider-proxy administrative surface (ROADMAP
// Phase 5.1): credential lifecycle states without secret values.
//
// Usage:
//
//	agents proxy providers
func runProxy(args []string, dataDir string) {
	if len(args) < 1 || args[0] != "providers" {
		fatal("usage: agents proxy providers | mcp list | keys ...")
	}
	p1 := openPhase1(dataDir)
	defer p1.Store.Close()
	if p1.ProxyRegistry == nil {
		fatal("provider proxy is not enabled; set provider_proxy.enabled in config.yaml")
	}
	statuses, err := p1.ProxyRegistry.Status(context.Background())
	if err != nil {
		fatal("%v", err)
	}
	if len(statuses) == 0 {
		fmt.Println("no providers configured")
		return
	}
	for _, s := range statuses {
		fmt.Printf("%s\n", s.Name)
		fmt.Printf("  base_url: %s\n", s.BaseURL)
		fmt.Printf("  state:    %s\n", s.CredentialState)
		fmt.Printf("  enabled:  %t\n", s.Enabled)
		fmt.Printf("  models:   %d allowlisted\n", len(s.Models))
	}
}

// runProxyKeys manages gateway client API keys (ROADMAP Phase 5.2).
//
// Usage:
//
//	agents proxy keys issue --principal NAME [--alias A]... [--project ID] [--rate N]
//	agents proxy keys list
//	agents proxy keys revoke --id ID
func runProxyKeys(args []string, dataDir string) {
	if len(args) < 1 {
		fatal("usage: agents proxy keys issue|list|revoke|usage")
	}
	p1 := openPhase1(dataDir)
	defer p1.Store.Close()
	if p1.ProxyKeys == nil {
		fatal("provider proxy is not enabled; set provider_proxy.enabled in config.yaml")
	}

	switch args[0] {
	case "issue":
		fs := parseFlags(args[1:])
		principal := fs.must("principal")
		var aliases []string
		for _, entry := range strings.Split(mustFlagOrEmpty(fs, "alias"), ",") {
			if strings.TrimSpace(entry) != "" {
				aliases = append(aliases, entry)
			}
		}
		rate := 60
		if rateRaw := mustFlagOrEmpty(fs, "rate"); rateRaw != "" {
			n := 0
			if _, err := fmt.Sscanf(rateRaw, "%d", &n); err == nil && n > 0 {
				rate = n
			}
		}
		issued, err := p1.ProxyKeys.Issue(context.Background(), application.IssueKeyInput{
			Principal:    principal,
			Aliases:      aliases,
			ProjectScope: mustFlagOrEmpty(fs, "project"),
			RatePerMin:   rate,
		})
		if err != nil {
			fatal("%v", err)
		}
		fmt.Printf("key id:     %s\n", issued.Record.ID)
		fmt.Printf("principal:  %s\n", issued.Record.Principal)
		fmt.Printf("aliases:    %s\n", issued.Record.Aliases)
		fmt.Printf("rate/min:   %d\n", issued.Record.RatePerMin)
		fmt.Printf("api key:    %s\n", issued.Plaintext)
		fmt.Println("(store this value now; it is shown once and cannot be recovered)")
	case "list":
		keys, err := p1.ProxyKeys.List(context.Background())
		if err != nil {
			fatal("%v", err)
		}
		if len(keys) == 0 {
			fmt.Println("no client keys")
			return
		}
		for _, k := range keys {
			fmt.Printf("id=%s principal=%s prefix=%s aliases=%s status=%s\n",
				k.ID, k.Principal, k.Prefix, k.Aliases, k.Status)
		}
	case "usage":
		runProxyUsage(args[1:], dataDir)
	case "revoke":
		fs := parseFlags(args[1:])
		id := fs.must("id")
		if err := p1.ProxyKeys.Revoke(context.Background(), id); err != nil {
			fatal("%v", err)
		}
		fmt.Printf("revoked key %s\n", id)
	default:
		fatal("unknown proxy keys subcommand %q; available: issue, list, revoke", args[0])
	}
}

// runProxyUsage prints recent usage records (admin view).
//
// Usage:
//
//	agents proxy usage [--principal NAME] [--limit N]
func runProxyUsage(args []string, dataDir string) {
	fs := parseFlags(args)
	p1 := openPhase1(dataDir)
	defer p1.Store.Close()
	if p1.ProxyGateway == nil {
		fatal("provider proxy is not enabled; set provider_proxy.enabled in config.yaml")
	}
	limit := 100
	if raw := mustFlagOrEmpty(fs, "limit"); raw != "" {
		if n := parsePositiveInt(raw); n > 0 {
			limit = n
		}
	}
	usage, err := p1.ProxyGateway.AllUsage(context.Background(), limit)
	if err != nil {
		fatal("%v", err)
	}
	if len(usage) == 0 {
		fmt.Println("no proxy usage recorded")
		return
	}
	for _, u := range usage {
		fmt.Printf("corr=%s principal=%s provider=%s model=%s alias=%s status=%s in=%d out=%d latency_ms=%d\n",
			u.CorrelationID, u.ClientPrincipal, u.Provider, u.Model, u.Alias,
			u.Status, u.InputTokens, u.OutputTokens, u.LatencyMillis)
	}
}

// parsePositiveInt parses a positive decimal integer, 0 on failure.
func parsePositiveInt(raw string) int {
	n := 0
	for _, c := range strings.TrimSpace(raw) {
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int(c-'0')
	}
	return n
}

func runProxyMCP(args []string, dataDir string) {
	if len(args) < 2 || args[0] != "list" {
		fatal("usage: agents proxy mcp list")
	}
	p1 := openPhase1(dataDir)
	defer p1.Store.Close()
	if p1.MCPRegistry == nil {
		fatal("provider proxy is not enabled; set provider_proxy.enabled in config.yaml")
	}
	statuses := p1.MCPRegistry.Status()
	if len(statuses) == 0 {
		fmt.Println("no mcp servers configured")
		return
	}
	for _, st := range statuses {
		fmt.Printf("%s\n  transport: %s\n  enabled:   %t\n  scope:     %q\n  tools:     %v\n",
			st.Name, st.Transport, st.Enabled, st.ProjectScope, st.AllowedTools)
	}
}
