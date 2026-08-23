package application

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rzv/agents-orchestrator/internal/adapters/idgen"
	"github.com/rzv/agents-orchestrator/internal/adapters/pathcanon"
	"github.com/rzv/agents-orchestrator/internal/adapters/sqlite"
	"github.com/rzv/agents-orchestrator/internal/adapters/vault"
	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

// newSecretManagerFixture builds a SecretManager over a real SQLite store and
// a real AES-256-GCM vault in temporary directories, together with one
// registered project.
func newSecretManagerFixture(t *testing.T) (*SecretManager, *sqlite.Store, domain.ID) {
	t.Helper()
	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })

	root := t.TempDir()
	keyPath := filepath.Join(root, "key")
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, []byte(hex.EncodeToString(raw)), 0o600); err != nil {
		t.Fatal(err)
	}
	v, err := vault.Open(root, keyPath)
	if err != nil {
		t.Fatal(err)
	}

	reg := NewRegisterProject(store, idgen.NewGenerator(), idgen.NewClock(), pathcanon.New())
	res, err := reg.Execute(ctx, RegisterProjectInput{
		Name:      "secrets-fixture",
		CreatedBy: "op",
		Resource:  ResourceInput{Type: domain.ResourceTypeGitRepo, Name: "secrets-fixture", URI: "/tmp/secrets-fixture"},
	})
	if err != nil {
		t.Fatalf("register project: %v", err)
	}

	mgr := NewSecretManager(store, v, idgen.NewGenerator(), idgen.NewClock())
	return mgr, store, res.Project.ID
}

// countAuditAction returns how many audit events carry the given action.
func countAuditAction(t *testing.T, store ports.Store, projectID domain.ID, action string) int {
	t.Helper()
	events, err := NewReadAudit(store).Execute(context.Background(), ReadAuditInput{ProjectID: projectID})
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range events {
		if e.Action == action {
			n++
		}
	}
	return n
}

func TestPutListRotateSecretLifecycle(t *testing.T) {
	mgr, store, pid := newSecretManagerFixture(t)
	ctx := context.Background()

	if _, err := mgr.PutSecret(ctx, PutSecretInput{ProjectID: pid, SecretID: "token", Value: []byte("first-value"), Actor: "op"}); err != nil {
		t.Fatalf("put: %v", err)
	}
	refs, err := mgr.ListSecrets(ctx, ListSecretsInput{ProjectID: pid})
	if err != nil || len(refs) != 1 || refs[0].ID != "token" || refs[0].Scope != "project:"+string(pid) {
		t.Fatalf("list after put: refs=%v err=%v", refs, err)
	}

	// Rotation of an unknown reference must fail closed.
	if _, err := mgr.RotateSecret(ctx, PutSecretInput{ProjectID: pid, SecretID: "missing", Value: []byte("x")}); err == nil {
		t.Fatal("rotate of unknown reference unexpectedly succeeded")
	}
	if n := countAuditAction(t, store, pid, "secret.rotated"); n != 0 {
		t.Fatalf("failed rotation audited %d events", n)
	}

	if _, err := mgr.RotateSecret(ctx, PutSecretInput{ProjectID: pid, SecretID: "token", Value: []byte("second-value")}); err != nil {
		t.Fatalf("rotate: %v", err)
	}
	if n := countAuditAction(t, store, pid, "secret.stored"); n != 1 {
		t.Fatalf("stored audit events = %d, want 1", n)
	}
	if n := countAuditAction(t, store, pid, "secret.rotated"); n != 1 {
		t.Fatalf("rotated audit events = %d, want 1", n)
	}
}

func TestSecretOperationsNeverExposePlaintext(t *testing.T) {
	mgr, store, pid := newSecretManagerFixture(t)
	ctx := context.Background()
	const secret = "super-secret-plaintext-42"

	if _, err := mgr.PutSecret(ctx, PutSecretInput{ProjectID: pid, SecretID: "api-key", Value: []byte(secret), Actor: "op"}); err != nil {
		t.Fatalf("put: %v", err)
	}
	if _, err := mgr.PutSecret(ctx, PutSecretInput{ProjectID: pid, SecretID: "", Value: []byte(secret)}); err == nil {
		t.Fatal("empty secret id unexpectedly accepted")
	}
	if _, err := mgr.PutSecret(ctx, PutSecretInput{ProjectID: pid, SecretID: "bad:id", Value: []byte(secret)}); err == nil {
		t.Fatal("colon-bearing secret id unexpectedly accepted")
	}

	events, err := NewReadAudit(store).Execute(ctx, ReadAuditInput{ProjectID: pid})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		if strings.Contains(e.Detail, secret) || strings.Contains(e.Actor, secret) {
			t.Fatalf("audit event leaks plaintext: %+v", e)
		}
	}
	refs, err := mgr.ListSecrets(ctx, ListSecretsInput{ProjectID: pid})
	if err != nil {
		t.Fatal(err)
	}
	for _, ref := range refs {
		if strings.Contains(ref.ID+ref.Scope, secret) {
			t.Fatalf("reference metadata leaks plaintext: %+v", ref)
		}
	}
}
