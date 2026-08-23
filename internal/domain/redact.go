package domain

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"sort"
	"strings"
)

// Redactor is a pure bounded streaming redactor for known secret values.
type Redactor struct {
	variants [][]byte
	tail     []byte
	keep     int
	ansi     ansiState
	matched  bool
}

type ansiState uint8

const (
	ansiText ansiState = iota
	ansiEscape
	ansiCSI
	ansiOSC
	ansiOSCEscape
)

func NewRedactor(values [][]byte) *Redactor {
	variants := SecretVariants(values)
	keep := 0
	for _, form := range variants {
		if len(form)-1 > keep {
			keep = len(form) - 1
		}
	}
	return &Redactor{variants: variants, keep: keep}
}

// SecretVariants returns the representations the redactor treats as known
// secret material. Callers use it before persistence to reject accidental argv
// copies, not to transform or expose a secret.
func SecretVariants(values [][]byte) [][]byte {
	seen := map[string]bool{}
	var variants [][]byte
	for _, value := range values {
		if len(value) == 0 {
			continue
		}
		hexValue := hex.EncodeToString(value)
		for _, form := range [][]byte{
			value,
			[]byte(base64.StdEncoding.EncodeToString(value)),
			[]byte(base64.RawStdEncoding.EncodeToString(value)),
			[]byte(base64.URLEncoding.EncodeToString(value)),
			[]byte(base64.RawURLEncoding.EncodeToString(value)),
			[]byte(hexValue),
			[]byte(strings.ToUpper(hexValue)),
		} {
			if len(form) == 0 || seen[string(form)] {
				continue
			}
			seen[string(form)] = true
			variants = append(variants, form)
		}
	}
	sort.Slice(variants, func(i, j int) bool { return len(variants[i]) > len(variants[j]) })
	return variants
}

// ContainsKnownSecret reports whether text includes any literal or encoded
// known-secret form. It intentionally returns no matching material.
func ContainsKnownSecret(text string, values [][]byte) bool {
	r := NewRedactor(values)
	_ = r.Write([]byte(text))
	_ = r.Close()
	return r.matched
}

// RedactKnownSecrets removes known literal and encoded forms from text. It is
// used at trust boundaries such as adapter errors, where an external command
// may echo input that has already passed application validation.
func RedactKnownSecrets(text string, values [][]byte) string {
	r := NewRedactor(values)
	return string(append(r.Write([]byte(text)), r.Close()...))
}

func (s *Redactor) Write(chunk []byte) []byte {
	for _, b := range chunk {
		s.consume(b)
	}
	return s.flush(false)
}

func (s *Redactor) Close() []byte {
	// Incomplete terminal control sequences are control data, not log text.
	s.ansi = ansiText
	return s.flush(true)
}

// consume normalizes ANSI control sequences before matching, but never creates
// a normalized copy of the input. Only non-control bytes enter the bounded
// look-behind buffer that is eventually redacted and persisted.
func (s *Redactor) consume(b byte) {
	switch s.ansi {
	case ansiText:
		if b == 0x1b {
			s.ansi = ansiEscape
			return
		}
		s.tail = append(s.tail, b)
	case ansiEscape:
		switch b {
		case '[':
			s.ansi = ansiCSI
		case ']':
			s.ansi = ansiOSC
		default:
			s.ansi = ansiText
		}
	case ansiCSI:
		if b >= 0x40 && b <= 0x7e {
			s.ansi = ansiText
		}
	case ansiOSC:
		switch b {
		case 0x07:
			s.ansi = ansiText
		case 0x1b:
			s.ansi = ansiOSCEscape
		}
	case ansiOSCEscape:
		if b == '\\' {
			s.ansi = ansiText
		} else if b != 0x1b {
			s.ansi = ansiOSC
		}
	}
}

func (s *Redactor) flush(closing bool) []byte {
	if closing {
		out := s.clean(s.tail)
		s.tail = nil
		return out
	}
	if len(s.tail) <= s.keep {
		return nil
	}
	cut := len(s.tail) - s.keep
	for _, variant := range s.variants {
		for from := 0; ; {
			at := bytes.Index(s.tail[from:], variant)
			if at < 0 {
				break
			}
			at += from
			if at < cut && at+len(variant) > cut {
				cut = at
			}
			from = at + 1
		}
	}
	out := s.clean(s.tail[:cut])
	s.tail = append(s.tail[:0], s.tail[cut:]...)
	return out
}
func (s *Redactor) clean(in []byte) []byte {
	for _, variant := range s.variants {
		if bytes.Contains(in, variant) {
			s.matched = true
		}
		in = bytes.ReplaceAll(in, variant, []byte("[REDACTED]"))
	}
	return in
}
