package v1

import (
	"testing"
)

// FuzzDecodeYAMLStrict feeds arbitrary bytes into the strict config decoder.
// Invariants (plan 005 §6 fuzzing): the decoder never panics on hostile input,
// and any successfully decoded config survives a marshal/decode round trip.
func FuzzDecodeYAMLStrict(f *testing.F) {
	f.Add([]byte("version: 1\nnode:\n  operator: local\nrunner:\n  type: shell\n  timeout: 1h\npolicy:\n  approval_required: false\n"))
	f.Add([]byte("version: 1\n"))
	f.Add([]byte("version: 2\n"))
	f.Add([]byte("unknown_key: true\n"))
	f.Add([]byte("version: [1\n"))
	f.Add([]byte(""))
	f.Add([]byte("\x00\x01\x02"))

	f.Fuzz(func(t *testing.T, raw []byte) {
		cfg, err := DecodeYAMLStrict(raw)
		if err != nil {
			return
		}
		remarshaled, err := MarshalYAML(cfg)
		if err != nil {
			t.Fatalf("marshal decoded config: %v", err)
		}
		if _, err := DecodeYAMLStrict(remarshaled); err != nil {
			t.Fatalf("round trip failed: %v\noriginal: %q\nremarshaled: %q", err, raw, remarshaled)
		}
	})
}
