package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
)

var ErrKeyRequired = errors.New("master key required")

// LoadMasterKey reads the master key from AGENTS_MASTER_KEY env var or ~/.agents/keyfile.
// Key rotation: for v1, rotate secrets individually via RotateSecret. Master key rotation
// requires re-encrypting all secrets with the new key — a batch operation for post-MVP.
func LoadMasterKey() ([]byte, error) {
	if keyHex := os.Getenv("AGENTS_MASTER_KEY"); keyHex != "" {
		key, err := hex.DecodeString(keyHex)
		if err != nil {
			return nil, fmt.Errorf("decode AGENTS_MASTER_KEY: %w", err)
		}
		if len(key) != 32 {
			return nil, fmt.Errorf("master key must be 32 bytes (64 hex chars), got %d", len(key))
		}
		return key, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, ErrKeyRequired
	}
	keyData, err := os.ReadFile(home + "/.agents/keyfile")
	if err != nil {
		return nil, fmt.Errorf("read keyfile: %w", err)
	}
	key, err := hex.DecodeString(string(keyData))
	if err != nil {
		return nil, fmt.Errorf("decode keyfile: %w", err)
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("master key must be 32 bytes (64 hex chars), got %d", len(key))
	}
	return key, nil
}

func Encrypt(plaintext []byte, key []byte) (ciphertext []byte, nonce []byte, err error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, nil, fmt.Errorf("create cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, nil, fmt.Errorf("create GCM: %w", err)
	}
	nonce = make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, nil, fmt.Errorf("generate nonce: %w", err)
	}
	ciphertext = gcm.Seal(nil, nonce, plaintext, nil)
	return ciphertext, nonce, nil
}

// Decrypt returns the plaintext. Callers must zero the returned slice after use
// to prevent secrets from lingering in memory:
//   defer func() { for i := range plaintext { plaintext[i] = 0 } }()
func Decrypt(ciphertext []byte, key []byte, nonce []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("create cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("create GCM: %w", err)
	}
	plaintext, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return nil, fmt.Errorf("decrypt: %w", err)
	}
	return plaintext, nil
}
