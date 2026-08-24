package main

import (
	"context"
	"fmt"
)

// runProxy exposes the provider-proxy administrative surface (ROADMAP
// Phase 5.1): credential lifecycle states without secret values.
//
// Usage:
//
//	agents proxy providers
func runProxy(args []string, dataDir string) {
	if len(args) < 1 || args[0] != "providers" {
		fatal("usage: agents proxy providers")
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
