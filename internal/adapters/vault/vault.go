// Package vault stores secret values encrypted at rest with AES-256-GCM.
//
// Validation of known-secret presence uses keyed HMAC fingerprints computed at
// Put time. ValidateNoSecretMaterial NEVER calls Resolve, AEAD Open, or any
// function that creates plaintext secret bytes (ADR-008 secret protocol: secrets
// are resolved only after policy authorization and immediately before spawn).
package vault

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

// fpVersion is the fingerprint scheme version. It is embedded in every
// fingerprint and manifest MAC so the scheme can evolve.
const fpVersion byte = 1

// Pre-persistence work limits (IR-09). Exceeding any limit fails closed without
// persistence, approval, provisioning, resolution, or spawn.
const (
	maxSecretRefs       = 32
	maxCandidateBytes   = 64 * 1024
	maxCandidateWindows = 262144
	maxHMACBytes        = 64 * 1024 * 1024
)

// Sentinel validation errors. Both produce generic external messages (IR-11);
// the distinction is internal only.
var (
	// errSecretMaterialDetected means a known-secret fingerprint matched a
	// candidate field. The request must not cross any durable boundary.
	errSecretMaterialDetected = errors.New("vault: request contains known secret material")
	// errValidationUnavailable means fingerprint metadata is missing, malformed,
	// tampered, or a work limit was exceeded. Validation fails closed.
	errValidationUnavailable = errors.New("vault: secret validation unavailable")
)

type fpRecord struct {
	Length int    `json:"l"`
	Digest string `json:"d"` // hex HMAC-SHA-256 fingerprint
}

type encrypted struct {
	KeyID        string     `json:"k"`
	Nonce        string     `json:"n"`
	Ciphertext   string     `json:"c"`
	Fingerprints []fpRecord `json:"fp,omitempty"`
	Manifest     string     `json:"m,omitempty"` // hex manifest MAC
}

// refRecord is the explicit scope/id index entry. Map keys are scope+":"+id,
// which is not reversibly parseable (scopes contain colons), so List needs an
// explicit index.
type refRecord struct {
	Scope string `json:"s"`
	ID    string `json:"i"`
}

// vaultDoc is the on-disk document. v1 documents wrap entries and the ref
// index; pre-release vaults that stored a bare map still load (their refs are
// indexed lazily on the next Put), consistent with the clean-break policy for
// unreleased state.
type vaultDoc struct {
	Version int                  `json:"v"`
	Entries map[string]encrypted `json:"entries"`
	Refs    []refRecord          `json:"refs"`
}

type Vault struct {
	path, keyID string
	aead        cipher.AEAD
	kFP         []byte // K_fingerprint derived via HKDF
	kMF         []byte // K_manifest derived via HKDF
	mu          sync.Mutex
}

var _ ports.SecretVault = (*Vault)(nil)

// Open reads the 0600 bootstrap key and creates an encrypted vault below state.
func Open(root, keyPath string) (*Vault, error) {
	raw, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, fmt.Errorf("vault: read key: %w", err)
	}
	key, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(key) != 32 {
		return nil, fmt.Errorf("vault: invalid key material")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("vault: cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("vault: gcm: %w", err)
	}
	return newVault(filepath.Join(root, "state", "vault.json"), "local-v1", key, aead), nil
}

// newVault constructs a Vault with derived fingerprint/manifest keys. Separated
// so tests can inject a counting AEAD to prove validation performs zero Open
// calls (T-01).
func newVault(path, keyID string, rootKey []byte, aead cipher.AEAD) *Vault {
	prk := hkdfExtract(nil, rootKey)
	return &Vault{
		path:  path,
		keyID: keyID,
		aead:  aead,
		kFP:   hkdfExpand(prk, []byte("agents/vault/fingerprint/v1"), 32),
		kMF:   hkdfExpand(prk, []byte("agents/vault/manifest/v1"), 32),
	}
}

func key(ref domain.SecretRef) string { return ref.Scope + ":" + ref.ID }

func (v *Vault) Put(ctx context.Context, ref domain.SecretRef, value []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.TrimSpace(ref.ID) == "" || strings.TrimSpace(ref.Scope) == "" || len(value) == 0 {
		return fmt.Errorf("vault: invalid secret reference or value")
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	nonce := make([]byte, v.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return fmt.Errorf("vault: nonce: %w", err)
	}
	ciphertext := v.aead.Seal(nil, nonce, value, []byte(key(ref)))
	nonceHex := hex.EncodeToString(nonce)
	ctHex := hex.EncodeToString(ciphertext)

	// Compute keyed fingerprints for every deduplicated variant (IR-03/04).
	// Owned copies prevent zeroing caller-owned data.
	variants := domain.SecretVariants([][]byte{value})
	owned := make([][]byte, len(variants))
	fps := make([]fpRecord, 0, len(variants))
	for i, vr := range variants {
		c := make([]byte, len(vr))
		copy(c, vr)
		owned[i] = c
		fps = append(fps, fpRecord{Length: len(c), Digest: hex.EncodeToString(fingerprintDigest(v.kFP, ref.Scope, ref.ID, c))})
	}
	// Zero vault-owned plaintext and encoded-variant buffers after fingerprint
	// generation (IR-06).
	for i := range owned {
		for j := range owned[i] {
			owned[i][j] = 0
		}
	}
	manifest := computeManifest(v.kMF, ref.Scope, ref.ID, v.keyID, nonceHex, ctHex, fps)
	doc, err := v.loadDoc()
	if err != nil {
		return err
	}
	doc.Entries[key(ref)] = encrypted{KeyID: v.keyID, Nonce: nonceHex, Ciphertext: ctHex, Fingerprints: fps, Manifest: manifest}
	v.setRef(&doc, ref)
	return v.saveDoc(doc)
}

// List returns every stored secret reference (scope and id only). Values,
// ciphertext, fingerprints and key material never leave the vault through it.
func (v *Vault) List(ctx context.Context) ([]domain.SecretRef, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	doc, err := v.loadDoc()
	if err != nil {
		return nil, err
	}
	refs := make([]domain.SecretRef, 0, len(doc.Refs))
	for _, r := range doc.Refs {
		refs = append(refs, domain.SecretRef{Scope: r.Scope, ID: r.ID})
	}
	sort.Slice(refs, func(i, j int) bool {
		if refs[i].Scope != refs[j].Scope {
			return refs[i].Scope < refs[j].Scope
		}
		return refs[i].ID < refs[j].ID
	})
	return refs, nil
}

// setRef adds ref to the document index when absent.
func (v *Vault) setRef(doc *vaultDoc, ref domain.SecretRef) {
	for _, r := range doc.Refs {
		if r.Scope == ref.Scope && r.ID == ref.ID {
			return
		}
	}
	doc.Refs = append(doc.Refs, refRecord{Scope: ref.Scope, ID: ref.ID})
}

func (v *Vault) Resolve(ctx context.Context, ref domain.SecretRef) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	entries, err := v.load()
	if err != nil {
		return nil, err
	}
	e, ok := entries[key(ref)]
	if !ok {
		return nil, fmt.Errorf("vault: secret reference not found")
	}
	if e.KeyID != v.keyID {
		return nil, fmt.Errorf("vault: unsupported key id")
	}
	nonce, err := hex.DecodeString(e.Nonce)
	if err != nil {
		return nil, fmt.Errorf("vault: invalid encrypted secret")
	}
	data, err := hex.DecodeString(e.Ciphertext)
	if err != nil {
		return nil, fmt.Errorf("vault: invalid encrypted secret")
	}
	plain, err := v.aead.Open(nil, nonce, data, []byte(key(ref)))
	if err != nil {
		return nil, fmt.Errorf("vault: decrypt secret: %w", err)
	}
	return plain, nil
}

// ValidateNoSecretMaterial prevents plaintext supplied in request metadata from
// crossing the durable snapshot boundary. It uses keyed HMAC fingerprints
// computed at Put time and NEVER calls Resolve, AEAD Open, or any function that
// creates plaintext secret bytes (ADR-008, IR-01).
func (v *Vault) ValidateNoSecretMaterial(ctx context.Context, refs []domain.SecretRef, fields []string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(refs) > maxSecretRefs {
		return errValidationUnavailable
	}
	fieldBytes := make([][]byte, len(fields))
	var candidateBytes int
	for i, f := range fields {
		fieldBytes[i] = []byte(f)
		candidateBytes += len(fieldBytes[i])
	}
	if candidateBytes > maxCandidateBytes {
		return errValidationUnavailable
	}
	v.mu.Lock()
	entries, err := v.load()
	v.mu.Unlock()
	if err != nil {
		return errValidationUnavailable
	}
	type refFPs struct {
		scope, secretID string
		fps             []fpRecord
	}
	loaded := make([]refFPs, 0, len(refs))
	var totalWindows, totalHMACBytes int
	for _, ref := range refs {
		e, ok := entries[key(ref)]
		if !ok {
			return errValidationUnavailable
		}
		if len(e.Fingerprints) == 0 || e.Manifest == "" {
			// IR-17: records without fingerprint metadata fail closed.
			return errValidationUnavailable
		}
		// Verify manifest MAC without decryption (IR-07).
		expected := computeManifest(v.kMF, ref.Scope, ref.ID, e.KeyID, e.Nonce, e.Ciphertext, e.Fingerprints)
		if !hmac.Equal([]byte(expected), []byte(e.Manifest)) {
			return errValidationUnavailable
		}
		loaded = append(loaded, refFPs{scope: ref.Scope, secretID: ref.ID, fps: e.Fingerprints})
		for _, fp := range e.Fingerprints {
			for _, fb := range fieldBytes {
				if fp.Length > 0 && fp.Length <= len(fb) {
					w := len(fb) - fp.Length + 1
					totalWindows += w
					totalHMACBytes += w * fp.Length
				}
			}
		}
		if totalWindows > maxCandidateWindows || totalHMACBytes > maxHMACBytes {
			return errValidationUnavailable
		}
	}
	// Scan every candidate window using scoped keyed HMAC fingerprints (IR-08).
	for _, rfp := range loaded {
		for _, fp := range rfp.fps {
			if fp.Length == 0 {
				continue
			}
			digest, derr := hex.DecodeString(fp.Digest)
			if derr != nil {
				return errValidationUnavailable
			}
			for _, fb := range fieldBytes {
				if fp.Length > len(fb) {
					continue
				}
				for start := 0; start+fp.Length <= len(fb); start++ {
					window := fb[start : start+fp.Length]
					cand := fingerprintDigest(v.kFP, rfp.scope, rfp.secretID, window)
					if subtle.ConstantTimeCompare(cand, digest) == 1 {
						return errSecretMaterialDetected
					}
				}
			}
		}
	}
	return nil
}

// loadDoc reads the vault document, accepting both the current wrapped format
// and the pre-release bare-map format.
func (v *Vault) loadDoc() (vaultDoc, error) {
	b, err := os.ReadFile(v.path)
	if os.IsNotExist(err) {
		return vaultDoc{Version: 1, Entries: map[string]encrypted{}}, nil
	}
	if err != nil {
		return vaultDoc{}, fmt.Errorf("vault: read: %w", err)
	}
	var legacy map[string]encrypted
	if err := json.Unmarshal(b, &legacy); err == nil && legacy != nil && len(legacy) > 0 {
		if _, wrapped := legacy["entries"]; !wrapped {
			return vaultDoc{Version: 1, Entries: legacy}, nil
		}
	}
	var doc vaultDoc
	if err := json.Unmarshal(b, &doc); err != nil {
		return vaultDoc{}, fmt.Errorf("vault: decode: %w", err)
	}
	if doc.Entries == nil {
		doc.Entries = map[string]encrypted{}
	}
	// An empty pre-release document normalizes to the current version.
	if doc.Version == 0 && len(doc.Entries) == 0 && len(doc.Refs) == 0 {
		doc.Version = 1
	}
	if doc.Version != 1 {
		return vaultDoc{}, fmt.Errorf("vault: unsupported document version %d", doc.Version)
	}
	return doc, nil
}

// load exposes just the entries for code paths that only read ciphertext
// metadata.
func (v *Vault) load() (map[string]encrypted, error) {
	doc, err := v.loadDoc()
	if err != nil {
		return nil, err
	}
	return doc.Entries, nil
}

func (v *Vault) saveDoc(doc vaultDoc) error {
	doc.Version = 1
	if doc.Entries == nil {
		doc.Entries = map[string]encrypted{}
	}
	if err := os.MkdirAll(filepath.Dir(v.path), 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	if err := os.WriteFile(v.path, b, 0o600); err != nil {
		return fmt.Errorf("vault: write: %w", err)
	}
	return os.Chmod(v.path, 0o600)
}

// fingerprintDigest computes a scoped keyed HMAC-SHA-256 over a length-prefixed
// canonical encoding of (version, scope, secretID, variantBytes). Identical
// values under different SecretRefs produce different digests (IR-04).
func fingerprintDigest(kFP []byte, scope, secretID string, variant []byte) []byte {
	mac := hmac.New(sha256.New, kFP)
	writeLP := func(b []byte) {
		var l [4]byte
		binary.BigEndian.PutUint32(l[:], uint32(len(b)))
		mac.Write(l[:])
		mac.Write(b)
	}
	mac.Write([]byte{fpVersion})
	writeLP([]byte(scope))
	writeLP([]byte(secretID))
	writeLP(variant)
	return mac.Sum(nil)
}

// computeManifest computes a keyed MAC over the canonical encoding of all
// integrity-relevant vault record fields (IR-05). This detects offline tampering
// of ciphertext, nonce, key id, or fingerprint records without decryption.
func computeManifest(kMF []byte, scope, secretID, keyID, nonce, ciphertext string, fps []fpRecord) string {
	mac := hmac.New(sha256.New, kMF)
	writeLP := func(b []byte) {
		var l [4]byte
		binary.BigEndian.PutUint32(l[:], uint32(len(b)))
		mac.Write(l[:])
		mac.Write(b)
	}
	mac.Write([]byte{fpVersion})
	writeLP([]byte(scope))
	writeLP([]byte(secretID))
	writeLP([]byte(keyID))
	writeLP([]byte(nonce))
	writeLP([]byte(ciphertext))
	sorted := append([]fpRecord(nil), fps...)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].Length != sorted[j].Length {
			return sorted[i].Length < sorted[j].Length
		}
		return sorted[i].Digest < sorted[j].Digest
	})
	var l [4]byte
	for _, fp := range sorted {
		mac.Write([]byte{fpVersion})
		binary.BigEndian.PutUint32(l[:], uint32(fp.Length))
		mac.Write(l[:])
		mac.Write([]byte(fp.Digest))
	}
	return hex.EncodeToString(mac.Sum(nil))
}

// hkdfExtract implements RFC 5869 HKDF-Extract with SHA-256.
func hkdfExtract(salt, ikm []byte) []byte {
	if len(salt) == 0 {
		salt = bytes.Repeat([]byte{0}, sha256.Size)
	}
	mac := hmac.New(sha256.New, salt)
	mac.Write(ikm)
	return mac.Sum(nil)
}

// hkdfExpand implements RFC 5869 HKDF-Expand with SHA-256.
func hkdfExpand(prk, info []byte, length int) []byte {
	hashLen := sha256.Size
	n := (length + hashLen - 1) / hashLen
	var t, okm []byte
	for i := 1; i <= n; i++ {
		mac := hmac.New(sha256.New, prk)
		mac.Write(t)
		mac.Write(info)
		mac.Write([]byte{byte(i)})
		t = mac.Sum(nil)
		okm = append(okm, t...)
	}
	return okm[:length]
}
