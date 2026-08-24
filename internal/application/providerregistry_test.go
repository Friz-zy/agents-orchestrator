package application_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rzv/agents-orchestrator/internal/adapters/idgen"
	"github.com/rzv/agents-orchestrator/internal/adapters/openaicompat"
	"github.com/rzv/agents-orchestrator/internal/adapters/sqlite"
	"github.com/rzv/agents-orchestrator/internal/application"
	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

const registrySecretValue = "registry-test-provider-key-9876"

// fakeVaultWithKeys is a minimal SecretVault double exposing only the
// resolution semantics the registry relies on.
type fakeVaultWithKeys struct {
	values map[domain.SecretRef][]byte
}

func (v *fakeVaultWithKeys) Put(_ context.Context, ref domain.SecretRef, value []byte) error {
	v.values[ref] = append([]byte(nil), value...)
	return nil
}
func (v *fakeVaultWithKeys) List(context.Context) ([]domain.SecretRef, error) {
	return nil, nil
}
func (v *fakeVaultWithKeys) ValidateNoSecretMaterial(context.Context, []domain.SecretRef, []string) error {
	return nil
}
func (v *fakeVaultWithKeys) Resolve(_ context.Context, ref domain.SecretRef) ([]byte, error) {
	if value, ok := v.values[ref]; ok {
		return append([]byte(nil), value...), nil
	}
	return nil, domain.ErrEmptyID // any error means "unresolvable"
}

func newRegistryFixture(t *testing.T) (*application.ProxyRegistry, ports.Store, *fakeVaultWithKeys) {
	t.Helper()
	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	vault := &fakeVaultWithKeys{values: map[domain.SecretRef][]byte{}}
	resolver := application.NewVaultCredentialResolver(vault)
	registry := application.NewProxyRegistry(store, idgen.NewGenerator(), idgen.NewClock(), resolver)
	return registry, store, vault
}

func configuredProvider(name, baseURL string, enabled bool) application.ConfiguredProvider {
	invoker, err := openaicompat.New(baseURL)
	if err != nil {
		panic(err)
	}
	return application.ConfiguredProvider{
		Name:           name,
		BaseURL:        baseURL,
		ModelAllowlist: []string{"m-1", "m-2"},
		Enabled:        enabled,
		CredentialRef:  domain.SecretRef{Scope: "project:proj_x", ID: name + "-key"},
		Invoker:        invoker,
		Streamer:       invoker,
	}
}

func TestProxyRegistryLifecycleAndAudit(t *testing.T) {
	ctx := context.Background()
	registry, store, vault := newRegistryFixture(t)

	ok := configuredProvider("good", "https://api.ok.example/v1", true)
	bad := configuredProvider("broken", "https://api.broken.example/v1", true)
	disabled := configuredProvider("off", "https://api.off.example/v1", false)
	// "broken" has no vault entry at all -> unresolvable at status time.
	vault.values[ok.CredentialRef] = []byte(registrySecretValue)

	err := registry.SeedFromConfig(ctx, []application.ConfiguredProvider{ok, bad, disabled})
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	// Duplicate registration is a configuration error.
	if err := registry.SeedFromConfig(ctx, []application.ConfiguredProvider{ok}); err == nil ||
		!strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("duplicate seed accepted: %v", err)
	}

	statuses, err := registry.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	states := map[string]string{}
	for _, s := range statuses {
		states[s.Name] = s.CredentialState
		if strings.Contains(strings.Join([]string{s.Name, s.BaseURL}, ","), registrySecretValue) {
			t.Fatal("status leaks secret material")
		}
	}
	if states["good"] != application.CredentialStateConfigured {
		t.Fatalf("good state = %q", states["good"])
	}
	if states["broken"] != application.CredentialStateUnresolvable {
		t.Fatalf("broken state = %q", states["broken"])
	}
	if states["off"] != application.CredentialStateDisabled {
		t.Fatalf("off state = %q (disabled must not probe the vault)", states["off"])
	}

	// Audit trail carries registration facts without secret values.
	events, err := application.NewReadAudit(store).Execute(ctx, application.ReadAuditInput{})
	if err != nil {
		t.Fatal(err)
	}
	registered := 0
	for _, e := range events {
		if e.Action != "proxy.provider_registered" {
			continue
		}
		registered++
		if strings.Contains(e.Detail, registrySecretValue) {
			t.Fatal("audit detail leaks provider credential")
		}
	}
	if registered != 3 {
		t.Fatalf("registered audit events = %d, want 3", registered)
	}

	// Dispatch helpers resolve material at the last responsible moment.
	material, _, err := registry.CredentialFor(ctx, "good")
	if err != nil || string(material) != registrySecretValue {
		t.Fatalf("credential resolve wrong: %v", err)
	}
	if _, _, err := registry.CredentialFor(ctx, "broken"); err == nil {
		t.Fatal("unresolvable credential dispatched")
	}
	if _, err := registry.InvokerFor("ghost"); err == nil {
		t.Fatal("unknown provider invoker returned")
	}
	if allowlist := registry.Allowlist("good"); len(allowlist) != 2 || allowlist[0] != "m-1" {
		t.Fatalf("allowlist = %v", allowlist)
	}
}
