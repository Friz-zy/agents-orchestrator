package domain

import (
	"bytes"
	"testing"
)

const (
	fuzzMaxSecretLen = 64
	fuzzMaxDataLen   = 8192
)

// redactionMarker is the fixed placeholder emitted by the redactor.
const redactionMarker = "[REDACTED]"

// assertNoSecretForms verifies that no literal or encoded secret form survives
// in redacted output. Marker occurrences are replaced with a sentinel byte
// guaranteed absent from the inputs: removing markers naively (with an empty
// replacement) would concatenate unrelated plaintext fragments around markers
// and fabricate phantom matches at the joints. A sentinel that occurs nowhere
// in the secret or data blocks those joints while preserving detection of any
// real leak adjacent to or inside surviving text.
func assertNoSecretForms(t *testing.T, out []byte, values [][]byte) {
	t.Helper()
	sentinel := uniqueSentinelByte(t, out, values)
	sanitized := bytes.ReplaceAll(out, []byte(redactionMarker), []byte{sentinel})
	for _, variant := range SecretVariants(values) {
		if bytes.Contains(sanitized, variant) {
			t.Fatalf("secret form %q survived redaction: output=%q", variant, out)
		}
	}
}

// uniqueSentinelByte returns a byte value that appears neither in out nor in
// any known-secret value, so substituting it for markers cannot create or
// destroy a match.
func uniqueSentinelByte(t *testing.T, out []byte, values [][]byte) byte {
	t.Helper()
	for candidate := 0; candidate < 256; candidate++ {
		b := byte(candidate)
		if bytes.IndexByte(out, b) >= 0 {
			continue
		}
		conflict := false
		for _, value := range values {
			if bytes.IndexByte(value, b) >= 0 {
				conflict = true
				break
			}
		}
		if !conflict {
			return b
		}
	}
	t.Skip("all 256 byte values occur in inputs; containment check undefined")
	return 0
}

// FuzzRedactKnownSecrets proves the core redaction invariant on arbitrary
// input: after RedactKnownSecrets, no literal or encoded form of the known
// secret remains in the output (plan 005 §4.2/§6).
func FuzzRedactKnownSecrets(f *testing.F) {
	f.Add([]byte("hunter2"), []byte("password=hunter2\nbase64:aHVudGVyMg=="))
	f.Add([]byte("tok"), []byte("atokb")) // partial overlaps around the secret
	f.Add([]byte("a"), []byte("aaaa"))
	f.Add([]byte("\x00\x01"), []byte("x\x00\x01y"))

	f.Fuzz(func(t *testing.T, secret, text []byte) {
		if len(secret) == 0 || len(secret) > fuzzMaxSecretLen || len(text) > fuzzMaxDataLen {
			t.Skip()
		}
		values := [][]byte{secret}
		out := RedactKnownSecrets(string(text), values)
		assertNoSecretForms(t, []byte(out), values)
	})
}

// FuzzStreamingRedactorChunks feeds arbitrary data through the streaming
// redactor in small chunks to attack chunk-boundary handling: the concatenated
// durable output must never contain any secret variant.
func FuzzStreamingRedactorChunks(f *testing.F) {
	f.Add([]byte("before hunter2 after"), []byte("hunter2"), uint8(1))
	f.Add(bytes.Repeat([]byte("x"), 64), []byte("xxxx"), uint8(3))
	f.Add([]byte("\x1b[31mhunter2\x1b[0m"), []byte("hunter2"), uint8(2))

	f.Fuzz(func(t *testing.T, data, secret []byte, chunkMod uint8) {
		if len(secret) == 0 || len(secret) > fuzzMaxSecretLen || len(data) > fuzzMaxDataLen {
			t.Skip()
		}
		values := [][]byte{secret}
		r := NewRedactor(values)
		var out bytes.Buffer
		size := int(chunkMod)%7 + 1 // chunk sizes 1..7 stress boundaries
		for i := 0; i < len(data); i += size {
			end := i + size
			if end > len(data) {
				end = len(data)
			}
			out.Write(r.Write(data[i:end]))
		}
		out.Write(r.Close())
		assertNoSecretForms(t, out.Bytes(), values)
	})
}
