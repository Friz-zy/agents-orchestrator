package idgen

import (
	"testing"
)

func TestRandomGeneratorUnique(t *testing.T) {
	g := NewGenerator()
	seen := make(map[string]bool, 100)
	for i := 0; i < 100; i++ {
		id, err := g.New()
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if id == "" {
			t.Fatal("empty id")
		}
		if seen[string(id)] {
			t.Fatalf("duplicate id generated: %s", id)
		}
		seen[string(id)] = true
	}
}

func TestPrefixedGenerator(t *testing.T) {
	g := NewPrefixed("task")
	for i := 0; i < 16; i++ {
		id, err := g.New()
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		s := string(id)
		if len(s) < 6 || s[:5] != "task_" {
			t.Fatalf("prefixed id %q missing prefix", s)
		}
	}
}

func TestSystemClock(t *testing.T) {
	c := NewClock()
	a := c.Now()
	b := c.Now()
	if b.Before(a) {
		t.Fatal("clock not monotonic-ish (Now went backwards)")
	}
}
