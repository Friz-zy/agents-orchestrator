package v1

import (
	"strings"
	"testing"

	"github.com/rzv/agents-orchestrator/internal/domain"
)

func validProxyYAML() string {
	return `
version: 1
node:
  operator: local
runner:
  type: shell
  timeout: 1h
provider_proxy:
  enabled: true
  max_request_bytes: 1048576
  providers:
    - name: upstream-a
      base_url: https://api.upstream.example/v1
      credential_ref:
        scope: project:proj_x
        id: provider-key
      models: ["m-1", "m-2"]
      enabled: true
  aliases:
    senior:
      candidates:
        - provider: upstream-a
          model: m-1
        - provider: upstream-a
          model: m-2
`
}

func TestProxyConfigAcceptsValidContract(t *testing.T) {
	cfg, err := DecodeYAMLStrict([]byte(validProxyYAML()))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if err := Validate(cfg); err != nil {
		t.Fatalf("validate: %v", err)
	}
	if len(cfg.Proxy.Providers) != 1 || len(cfg.Proxy.Aliases["senior"].Candidates) != 2 {
		t.Fatalf("proxy config parsed wrong: %+v", cfg.Proxy)
	}
}

// TestProxyConfigRejectsPlaintextCredentials pins the schema-first refusal of
// credential material: no such fields exist, so the strict decoder rejects
// them as unknown keys before any validation runs.
func TestProxyConfigRejectsPlaintextCredentials(t *testing.T) {
	for _, field := range []string{"api_key", "apikey", "token", "secret"} {
		yamlBytes := strings.Replace(validProxyYAML(),
			"      enabled: true\n",
			"      enabled: true\n      "+field+": sk-live-danger\n", 1)
		if _, err := DecodeYAMLStrict([]byte(yamlBytes)); err == nil {
			t.Fatalf("plaintext credential field %q accepted", field)
		} else if !strings.Contains(err.Error(), "unknown field") && !strings.Contains(err.Error(), field) {
			t.Fatalf("field %q rejected with unexpected error: %v", field, err)
		}
	}
	// Top-level attempts are equally impossible.
	if _, err := DecodeYAMLStrict([]byte(strings.Replace(validProxyYAML(),
		"provider_proxy:", "provider_proxy:\n  openai_api_key: sk-x", 1))); err == nil {
		t.Fatal("top-level plaintext credential accepted")
	}
}

func TestProxyConfigValidationFailures(t *testing.T) {
	httpBase := strings.Replace(validProxyYAML(), "https://", "http://", 1)
	cfg, _ := DecodeYAMLStrict([]byte(httpBase))
	if err := Validate(cfg); err == nil || !strings.Contains(err.Error(), "must use https") {
		t.Fatalf("http base_url accepted: %v", err)
	}

	noCred := strings.Replace(validProxyYAML(),
		"      credential_ref:\n        scope: project:proj_x\n        id: provider-key\n", "", 1)
	cfg, _ = DecodeYAMLStrict([]byte(noCred))
	if err := Validate(cfg); err == nil || !strings.Contains(err.Error(), "credential_ref") {
		t.Fatalf("missing credential ref accepted: %v", err)
	}

	unknownProvider := strings.Replace(validProxyYAML(),
		"          model: m-1\n        - provider: upstream-a",
		"          model: m-1\n        - provider: ghost", 1)
	cfg, _ = DecodeYAMLStrict([]byte(unknownProvider))
	if err := Validate(cfg); err == nil || !strings.Contains(err.Error(), "unknown provider") {
		t.Fatalf("alias to unknown provider accepted: %v", err)
	}
}

func TestValidateProxyUsageRecord(t *testing.T) {
	base := domain.ProxyUsageRecord{
		CorrelationID: "corr-1", Provider: "p", Model: "m", ClientPrincipal: "client",
		Status: "ok", CostEstimateNano: 5, CostEstimated: true,
	}
	// Estimated cost without confirmation is legal and must stay marked.
	if err := domain.ValidateProxyUsageRecord(base); err != nil {
		t.Fatalf("estimated record rejected: %v", err)
	}
	// Confirmed-looking cost without the estimate flag is dishonest.
	confirmed := base
	confirmed.CostEstimated = false
	confirmed.CostEstimateNano = 0
	confirmed.InputTokens = 10 // confirmed records may carry real cost later
	if err := domain.ValidateProxyUsageRecord(confirmed); err != nil {
		t.Fatalf("zero-cost unconfirmed record rejected: %v", err)
	}
	negative := base
	negative.InputTokens = -1
	if err := domain.ValidateProxyUsageRecord(negative); err == nil {
		t.Fatal("negative tokens accepted")
	}
	badStatus := base
	badStatus.Status = "weird"
	if err := domain.ValidateProxyUsageRecord(badStatus); err == nil {
		t.Fatal("unknown status accepted")
	}

	if _, err := domain.NewProxyTerminalError("bogus-code", "msg", "corr"); err == nil {
		t.Fatal("invalid error code accepted by constructor")
	}
	te, err := domain.NewProxyTerminalError(domain.ProxyErrNoHealthyCandidate, "all candidates failed", "corr-9")
	if err != nil {
		t.Fatalf("terminal error construction: %v", err)
	}
	if !strings.Contains(te.Error(), "no_healthy_candidate") || !strings.Contains(te.Error(), "corr-9") {
		t.Fatalf("terminal error formatting wrong: %s", te.Error())
	}
}

func TestProxyConfigLoopbackHTTPAllowed(t *testing.T) {
	loopback := strings.Replace(validProxyYAML(),
		"https://api.upstream.example/v1", "http://127.0.0.1:8000/v1", 1)
	cfg, err := DecodeYAMLStrict([]byte(loopback))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if err := Validate(cfg); err != nil {
		t.Fatalf("loopback http upstream rejected: %v", err)
	}
	// External plain http stays forbidden.
	external := strings.Replace(validProxyYAML(), "https://", "http://", 1)
	cfg, _ = DecodeYAMLStrict([]byte(external))
	if err := Validate(cfg); err == nil || !strings.Contains(err.Error(), "must use https") {
		t.Fatalf("external http accepted: %v", err)
	}
}

func TestMCPServerConfigValidation(t *testing.T) {
	base := `
version: 1
node:
  operator: local
runner:
  type: shell
  timeout: 1h
provider_proxy:
  enabled: true
  mcp_servers:
    - name: fs
      transport: stdio
      command: ["/usr/local/bin/fs-mcp"]
      project_scope: "project:proj_x"
      allowed_tools: ["read_file", "write_file"]
`
	cfg, err := DecodeYAMLStrict([]byte(base))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if err := Validate(cfg); err != nil {
		t.Fatalf("valid stdio server rejected: %v", err)
	}

	// url on stdio transport is a configuration error.
	badURL := strings.Replace(base, `command: ["/usr/local/bin/fs-mcp"]`,
		"command: [x]\n      url: https://x.example", 1)
	cfg, _ = DecodeYAMLStrict([]byte(badURL))
	if err := Validate(cfg); err == nil || !strings.Contains(err.Error(), "invalid for stdio") {
		t.Fatalf("stdio+url accepted: %v", err)
	}

	// http transport requires an https (or loopback) URL.
	httpSrv := strings.Replace(strings.Replace(base,
		"transport: stdio", "transport: http", 1),
		`command: ["/usr/local/bin/fs-mcp"]`, "url: http://api.example.com", 1)
	cfg, _ = DecodeYAMLStrict([]byte(httpSrv))
	if err := Validate(cfg); err == nil || !strings.Contains(err.Error(), "must use https") {
		t.Fatalf("external http mcp accepted: %v", err)
	}

	loopback := strings.Replace(strings.Replace(base,
		"transport: stdio", "transport: http", 1),
		`command: ["/usr/local/bin/fs-mcp"]`, "url: http://127.0.0.1:8080", 1)
	cfg, _ = DecodeYAMLStrict([]byte(loopback))
	if err := Validate(cfg); err != nil {
		t.Fatalf("loopback http mcp rejected: %v", err)
	}
}

// TestMultipleInstancesOfSameKind pins the "N accounts per provider" model:
// two OpenAI instances with different names and credential refs coexist.
func TestMultipleInstancesOfSameKind(t *testing.T) {
	cfgText := `
version: 1
node:
  operator: local
runner:
  type: shell
  timeout: 1h
provider_proxy:
  enabled: true
  providers:
    - name: openai-personal
      kind: openai
      credential_ref: {scope: "project:p", id: key-a}
    - name: openai-work
      kind: openai
      base_url: https://custom-gateway.corp/openai   # enterprise override
      credential_ref: {scope: "project:p", id: key-b}
`
	cfg, err := DecodeYAMLStrict([]byte(cfgText))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if err := Validate(cfg); err != nil {
		t.Fatalf("two instances rejected: %v", err)
	}
	a, b := cfg.Proxy.Providers[0], cfg.Proxy.Providers[1]
	effectiveA, err := EffectiveBaseURL(a.Kind, a.BaseURL)
	if err != nil || effectiveA != "https://api.openai.com/v1" {
		t.Fatalf("kind default resolution wrong: %q err=%v", effectiveA, err)
	}
	if b.BaseURL != "https://custom-gateway.corp/openai" {
		t.Fatalf("override lost on b: %q", b.BaseURL)
	}
}
