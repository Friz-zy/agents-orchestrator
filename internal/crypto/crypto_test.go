package crypto_test

import (
	"testing"

	crypto "github.com/rzv/agents-orchestrator/internal/crypto"
)

func TestEncryptDecryptRoundTrip(t *testing.T) {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i)
	}

	plaintext := []byte("secret-value-12345")
	ct, nonce, err := crypto.Encrypt(plaintext, key)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}

	got, err := crypto.Decrypt(ct, key, nonce)
	if err != nil {
		t.Fatalf("Decrypt: %v", err)
	}

	if string(got) != string(plaintext) {
		t.Errorf("decrypted = %q, want %q", got, plaintext)
	}
}

func TestDecryptWrongKey(t *testing.T) {
	k1 := make([]byte, 32)
	k2 := make([]byte, 32)
	k2[0] = 1

	ct, nonce, _ := crypto.Encrypt([]byte("test"), k1)
	_, err := crypto.Decrypt(ct, k2, nonce)
	if err == nil {
		t.Error("decrypt with wrong key should fail")
	}
}
