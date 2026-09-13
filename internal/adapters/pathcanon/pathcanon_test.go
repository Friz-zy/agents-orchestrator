package pathcanon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCanonicalLocalURIResolvesRelative(t *testing.T) {
	c := New()
	got, err := c.CanonicalLocalURI(filepath.Join("some", "relative", "path"))
	if err != nil {
		t.Fatalf("CanonicalLocalURI: %v", err)
	}
	if !filepath.IsAbs(got) {
		t.Fatalf("expected absolute, got %q", got)
	}
	if filepath.Clean(got) != got {
		t.Fatalf("expected cleaned, got %q", got)
	}
}

func TestCanonicalLocalURIPreservesAbsolute(t *testing.T) {
	c := New()
	in := "/var/lib/agents/x"
	got, err := c.CanonicalLocalURI(in)
	if err != nil {
		t.Fatalf("CanonicalLocalURI: %v", err)
	}
	if got != in {
		t.Fatalf("absolute input altered: %q -> %q", in, got)
	}
}

func TestCanonicalLocalURIDotSegments(t *testing.T) {
	c := New()
	got, err := c.CanonicalLocalURI("/var/lib/../lib/agents/./x")
	if err != nil {
		t.Fatalf("CanonicalLocalURI: %v", err)
	}
	if got != "/var/lib/agents/x" {
		t.Fatalf("dot segments not cleaned: %q", got)
	}
	if strings.Contains(got, "..") {
		t.Fatalf("result contains ..: %q", got)
	}
}

func TestCanonicalLocalURIRejectsEmpty(t *testing.T) {
	c := New()
	if _, err := c.CanonicalLocalURI("   "); err == nil {
		t.Fatal("expected error for empty local uri, got nil")
	}
}

func TestCanonicalExistingLocalURIResolvesPhysicalDirectory(t *testing.T) {
	physical := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(physical, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	got, err := New().CanonicalExistingLocalURI(link)
	if err != nil {
		t.Fatal(err)
	}
	if got != physical {
		t.Fatalf("physical path = %q, want %q", got, physical)
	}
	if _, err := New().CanonicalExistingLocalURI(filepath.Join(physical, "missing")); err == nil {
		t.Fatal("missing path accepted")
	}
	file := filepath.Join(physical, "file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := New().CanonicalExistingLocalURI(file); err == nil {
		t.Fatal("regular file accepted as a working directory")
	}
}
