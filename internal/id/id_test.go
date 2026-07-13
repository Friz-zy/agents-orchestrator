package id_test

import (
	"testing"
	"github.com/rzv/agents-orchestrator/internal/id"
)

func TestNewUnique(t *testing.T) {
	seen := make(map[string]bool)
	for i := 0; i < 100; i++ {
		s, err := id.New()
		if err != nil {
			t.Fatalf("id.New() error = %v", err)
		}
		if seen[s] {
			t.Errorf("duplicate ID generated: %s", s)
		}
		seen[s] = true
	}
}

func TestNewFormat(t *testing.T) {
	s, err := id.New()
	if err != nil {
		t.Fatalf("id.New() error = %v", err)
	}
	if len(s) == 0 {
		t.Error("id should not be empty")
	}
	parts := 0
	for _, c := range s {
		if c == '-' {
			parts++
		}
	}
	if parts != 4 {
		t.Errorf("expected 4 dashes in UUID format, got %d: %s", parts, s)
	}
	if len(s) != 36 {
		t.Errorf("expected 36 chars, got %d: %s", len(s), s)
	}
}

func TestNewNotEmpty(t *testing.T) {
	s, err := id.New()
	if err != nil {
		t.Fatalf("id.New() error = %v", err)
	}
	if s == "" {
		t.Error("id.New() should not return empty string")
	}
}
