package vault

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rzv/agents-orchestrator/internal/domain"
)

// countingAEAD wraps cipher.AEAD and panics on Open so tests can prove
// validation performs zero decrypt calls (T-01).
type countingAEAD struct {
	inner    cipher.AEAD
	opens    int
	panicked bool
}

func (c *countingAEAD) NonceSize() int { return c.inner.NonceSize() }
func (c *countingAEAD) Overhead() int  { return c.inner.Overhead() }
func (c *countingAEAD) Seal(dst, nonce, plaintext, additionalData []byte) []byte {
	return c.inner.Seal(dst, nonce, plaintext, additionalData)
}
func (c *countingAEAD) Open(dst, nonce, ciphertext, additionalData []byte) ([]byte, error) {
	c.opens++
	if c.panicked {
		panic("countingAEAD: Open called during validation")
	}
	return c.inner.Open(dst, nonce, ciphertext, additionalData)
}

func setupVault(t *testing.T) (*Vault, string) {
	t.Helper()
	root := t.TempDir()
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	keyPath := filepath.Join(root, "key")
	if err := os.WriteFile(keyPath, []byte(hex.EncodeToString(key)), 0o600); err != nil {
		t.Fatal(err)
	}
	v, err := Open(root, keyPath)
	if err != nil {
		t.Fatal(err)
	}
	return v, root
}

func TestVaultEncryptsAndScopesSecretValues(t *testing.T) {
	root := t.TempDir()
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	keyPath := filepath.Join(root, "key")
	if err := os.WriteFile(keyPath, []byte(hex.EncodeToString(key)), 0o600); err != nil {
		t.Fatal(err)
	}
	v, err := Open(root, keyPath)
	if err != nil {
		t.Fatal(err)
	}
	ref := domain.SecretRef{ID: "id", Scope: "project:p"}
	plain := []byte("never-plaintext")
	if err := v.Put(context.Background(), ref, plain); err != nil {
		t.Fatal(err)
	}
	stored, err := os.ReadFile(filepath.Join(root, "state", "vault.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(stored), string(plain)) {
		t.Fatal("vault persisted plaintext")
	}
	got, err := v.Resolve(context.Background(), ref)
	if err != nil || string(got) != string(plain) {
		t.Fatalf("resolve=%q err=%v", got, err)
	}
	if _, err := v.Resolve(context.Background(), domain.SecretRef{ID: "id", Scope: "project:other"}); err == nil {
		t.Fatal("scope substitution resolved a secret")
	}
}

// T-01: validation performs ZERO AEAD Open / decrypt calls.
func TestValidateNoDecryptCalls(t *testing.T) {
	root := t.TempDir()
	rawKey := make([]byte, 32)
	for i := range rawKey {
		rawKey[i] = byte(i + 1)
	}
	block, err := aes.NewCipher(rawKey)
	if err != nil {
		t.Fatal(err)
	}
	realAEAD, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	vaultPath := filepath.Join(root, "state", "vault.json")
	ca := &countingAEAD{inner: realAEAD, panicked: true}
	v := newVault(vaultPath, "local-v1", rawKey, ca)
	ref := domain.SecretRef{ID: "tok", Scope: "project:p1"}
	// Turn off panic for Put, then back on for validation.
	ca.panicked = false
	if err := v.Put(context.Background(), ref, []byte("hunter2-secret")); err != nil {
		t.Fatal(err)
	}
	ca.panicked = true
	opensBefore := ca.opens
	// Non-matching fields: validation must succeed without any Open call.
	if err := v.ValidateNoSecretMaterial(context.Background(), []domain.SecretRef{ref}, []string{"safe-field", "not-a-secret"}); err != nil {
		t.Fatalf("unexpected validation error: %v", err)
	}
	if ca.opens != opensBefore {
		t.Fatalf("validation performed %d Open calls; expected 0", ca.opens-opensBefore)
	}
	// Matching field: detection must still occur without any Open call.
	ca.panicked = true
	err = v.ValidateNoSecretMaterial(context.Background(), []domain.SecretRef{ref}, []string{"hunter2-secret"})
	if !errors.Is(err, errSecretMaterialDetected) {
		t.Fatalf("expected secret material detected, got %v", err)
	}
	if ca.opens != opensBefore {
		t.Fatalf("matching validation performed %d Open calls; expected 0", ca.opens-opensBefore)
	}
}

// T-02: all variant forms (exact, prefix, middle, suffix) are detected.
func TestValidateDetectsAllVariantPositions(t *testing.T) {
	v, _ := setupVault(t)
	ref := domain.SecretRef{ID: "s1", Scope: "project:p"}
	secret := []byte("super-secret-value")
	if err := v.Put(context.Background(), ref, secret); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	refs := []domain.SecretRef{ref}
	cases := []string{
		"super-secret-value",              // exact
		"echo super-secret-value && done", // middle
		"super-secret-value-extra",        // prefix
		"prefix super-secret-value",       // suffix
		"--flag=super-secret-value",       // embedded
		hex.EncodeToString(secret),        // hex variant
	}
	for _, c := range cases {
		if err := v.ValidateNoSecretMaterial(ctx, refs, []string{c}); !errors.Is(err, errSecretMaterialDetected) {
			t.Fatalf("expected detection for field %q, got %v", c, err)
		}
	}
	// Non-matching field must pass.
	if err := v.ValidateNoSecretMaterial(ctx, refs, []string{"totally-safe-content"}); err != nil {
		t.Fatalf("unexpected detection for safe field: %v", err)
	}
}

// T-05: tampering fingerprint/manifest/ciphertext fails closed without decryption.
func TestValidateFailsClosedOnTamper(t *testing.T) {
	v, root := setupVault(t)
	ref := domain.SecretRef{ID: "t1", Scope: "project:p"}
	if err := v.Put(context.Background(), ref, []byte("tampercheck")); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	refs := []domain.SecretRef{ref}
	// Baseline: safe field validates.
	if err := v.ValidateNoSecretMaterial(ctx, refs, []string{"safe"}); err != nil {
		t.Fatalf("baseline validation failed: %v", err)
	}
	tamper := func(name string, fn func(e *encrypted)) {
		t.Helper()
		v.mu.Lock()
		doc, err := v.loadDoc()
		v.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		e := doc.Entries[key(ref)]
		fn(&e)
		doc.Entries[key(ref)] = e
		if err := v.saveDoc(doc); err != nil {
			t.Fatal(err)
		}
		err = v.ValidateNoSecretMaterial(ctx, refs, []string{"safe"})
		if !errors.Is(err, errValidationUnavailable) {
			t.Fatalf("%s: expected errValidationUnavailable, got %v", name, err)
		}
	}
	tamper("manifest", func(e *encrypted) { e.Manifest = "deadbeef" })
	// Restore correct manifest for subsequent tamper tests.
	v.mu.Lock()
	restoreDoc, _ := v.loadDoc()
	v.mu.Unlock()
	orig := restoreDoc.Entries[key(ref)]
	saveOriginal := func() {
		t.Helper()
		v.mu.Lock()
		doc, err := v.loadDoc()
		v.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		doc.Entries[key(ref)] = orig
		if err := v.saveDoc(doc); err != nil {
			t.Fatal(err)
		}
	}
	_ = root
	tamper("fingerprint-digest", func(e *encrypted) {
		if len(e.Fingerprints) > 0 {
			e.Fingerprints[0].Digest = "00"
		}
	})
	saveOriginal()
	tamper("fingerprint-length", func(e *encrypted) {
		if len(e.Fingerprints) > 0 {
			e.Fingerprints[0].Length = 999
		}
	})
	saveOriginal()
	tamper("ciphertext", func(e *encrypted) { e.Ciphertext = "00" })
}

// T-06: storage contains no plaintext; identical values under different refs
// have different fingerprints.
func TestNoPlaintextAndScopedFingerprints(t *testing.T) {
	v, root := setupVault(t)
	secret := []byte("shared-secret-123")
	refA := domain.SecretRef{ID: "a", Scope: "project:p1"}
	refB := domain.SecretRef{ID: "b", Scope: "project:p2"}
	if err := v.Put(context.Background(), refA, secret); err != nil {
		t.Fatal(err)
	}
	if err := v.Put(context.Background(), refB, secret); err != nil {
		t.Fatal(err)
	}
	stored, err := os.ReadFile(filepath.Join(root, "state", "vault.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(stored), string(secret)) {
		t.Fatal("vault persisted plaintext")
	}
	if strings.Contains(string(stored), hex.EncodeToString(secret)) {
		t.Fatal("vault persisted hex variant")
	}
	// Verify fingerprints differ for same value under different refs.
	v.mu.Lock()
	entries, _ := v.load()
	v.mu.Unlock()
	eA := entries[key(refA)]
	eB := entries[key(refB)]
	if len(eA.Fingerprints) == 0 || len(eB.Fingerprints) == 0 {
		t.Fatal("missing fingerprints")
	}
	fpA := eA.Fingerprints[0].Digest
	fpB := eB.Fingerprints[0].Digest
	if fpA == fpB {
		t.Fatal("identical values under different refs have identical fingerprints")
	}
}

// T-07: rotation changes ciphertext, fingerprints, and manifest; old value is
// no longer detected and the new value is detected.
func TestSecretRotation(t *testing.T) {
	v, _ := setupVault(t)
	ref := domain.SecretRef{ID: "rot", Scope: "project:p"}
	oldVal := []byte("old-secret-value")
	newVal := []byte("new-secret-value")
	if err := v.Put(context.Background(), ref, oldVal); err != nil {
		t.Fatal(err)
	}
	v.mu.Lock()
	entriesBefore, _ := v.load()
	v.mu.Unlock()
	before := entriesBefore[key(ref)]
	if err := v.Put(context.Background(), ref, newVal); err != nil {
		t.Fatal(err)
	}
	v.mu.Lock()
	entriesAfter, _ := v.load()
	v.mu.Unlock()
	after := entriesAfter[key(ref)]
	if after.Ciphertext == before.Ciphertext || after.Manifest == before.Manifest {
		t.Fatal("rotation did not change ciphertext or manifest")
	}
	ctx := context.Background()
	refs := []domain.SecretRef{ref}
	// Old value should no longer be detected.
	if err := v.ValidateNoSecretMaterial(ctx, refs, []string{string(oldVal)}); err != nil {
		t.Fatalf("old value still detected after rotation: %v", err)
	}
	// New value should be detected.
	if err := v.ValidateNoSecretMaterial(ctx, refs, []string{string(newVal)}); !errors.Is(err, errSecretMaterialDetected) {
		t.Fatalf("new value not detected after rotation: %v", err)
	}
}

// T-08: work-limit boundaries fail closed.
func TestWorkLimitsFailClosed(t *testing.T) {
	v, _ := setupVault(t)
	ref := domain.SecretRef{ID: "wl", Scope: "project:p"}
	if err := v.Put(context.Background(), ref, []byte("limit-secret")); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	// Too many refs.
	manyRefs := make([]domain.SecretRef, maxSecretRefs+1)
	for i := range manyRefs {
		manyRefs[i] = ref
	}
	if err := v.ValidateNoSecretMaterial(ctx, manyRefs, []string{"safe"}); !errors.Is(err, errValidationUnavailable) {
		t.Fatalf("expected work-limit failure for too many refs, got %v", err)
	}
	// Too many candidate bytes.
	bigField := strings.Repeat("x", maxCandidateBytes+1)
	if err := v.ValidateNoSecretMaterial(ctx, []domain.SecretRef{ref}, []string{bigField}); !errors.Is(err, errValidationUnavailable) {
		t.Fatalf("expected work-limit failure for candidate bytes, got %v", err)
	}
}

// Validation of missing/malformed records fails closed (IR-17).
func TestValidateMissingFingerprintsFailsClosed(t *testing.T) {
	v, _ := setupVault(t)
	ref := domain.SecretRef{ID: "mf", Scope: "project:p"}
	if err := v.Put(context.Background(), ref, []byte("check-secret")); err != nil {
		t.Fatal(err)
	}
	// Strip fingerprint metadata to simulate a legacy record.
	v.mu.Lock()
	doc, _ := v.loadDoc()
	v.mu.Unlock()
	e := doc.Entries[key(ref)]
	e.Fingerprints = nil
	e.Manifest = ""
	doc.Entries[key(ref)] = e
	if err := v.saveDoc(doc); err != nil {
		t.Fatal(err)
	}
	err := v.ValidateNoSecretMaterial(context.Background(), []domain.SecretRef{ref}, []string{"safe"})
	if !errors.Is(err, errValidationUnavailable) {
		t.Fatalf("expected errValidationUnavailable for missing fingerprints, got %v", err)
	}
}
