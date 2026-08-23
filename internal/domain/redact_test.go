package domain

import (
	"encoding/base64"
	"encoding/hex"
	"strings"
	"testing"
)

func TestRedactorRemovesChunkedANSIAndEncodedSecrets(t *testing.T) {
	secret := []byte("s3cr3t-value")
	r := NewRedactor([][]byte{secret})
	var out string
	for _, chunk := range [][]byte{
		[]byte("before s3cr"), []byte("3t-value after\n"),
		[]byte("\x1b[31ms3cr"), []byte("3t-value\x1b[0m\n"),
		[]byte("line-one\ns3\x1b[1mcr3t-value\nline-two\n"),
		[]byte(base64.StdEncoding.EncodeToString(secret)), []byte(base64.RawStdEncoding.EncodeToString(secret)),
		[]byte(base64.URLEncoding.EncodeToString(secret)), []byte(base64.RawURLEncoding.EncodeToString(secret)),
		[]byte(hex.EncodeToString(secret)), []byte(strings.ToUpper(hex.EncodeToString(secret))),
	} {
		out += string(r.Write(chunk))
	}
	out += string(r.Close())
	for _, variant := range SecretVariants([][]byte{secret}) {
		if strings.Contains(out, string(variant)) {
			t.Fatalf("secret variant leaked through redactor: %q", out)
		}
	}
	if strings.Contains(out, "\x1b") {
		t.Fatalf("ANSI control sequence leaked through redactor: %q", out)
	}
	if strings.Contains(out, string(secret)) || strings.Contains(out, base64.StdEncoding.EncodeToString(secret)) {
		t.Fatalf("secret leaked through redactor: %q", out)
	}
	if strings.Count(out, "[REDACTED]") < 9 {
		t.Fatalf("expected redaction markers, got %q", out)
	}
}

func TestContainsKnownSecretNormalizesANSI(t *testing.T) {
	secret := []byte("s3cr3t-value")
	if !ContainsKnownSecret("prefix s3\x1b[31mcr3t-value suffix", [][]byte{secret}) {
		t.Fatal("ANSI-obfuscated secret was not detected")
	}
}
