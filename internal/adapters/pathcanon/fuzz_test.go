package pathcanon

import (
	"path/filepath"
	"strings"
	"testing"
)

// FuzzCanonicalLocalURI verifies path normalization invariants under hostile
// input (plan 005 §6 fuzzing): canonicalization never panics, never returns a
// relative or uncleaned path, contains no traversal segments, and is a fixed
// point when reapplied.
func FuzzCanonicalLocalURI(f *testing.F) {
	f.Add("/abs/path")
	f.Add("relative/path")
	f.Add("../../etc/passwd")
	f.Add("/a/../b/../..")
	f.Add("//double//slash//")
	f.Add(".")
	f.Add("..")
	f.Add("")
	f.Add(" \t ")
	f.Add("/tmp/x\x00y")

	f.Fuzz(func(t *testing.T, raw string) {
		c := New()
		res, err := c.CanonicalLocalURI(raw)
		if err != nil {
			return
		}
		if !filepath.IsAbs(res) {
			t.Fatalf("canonical form is relative: %q from %q", res, raw)
		}
		if res != filepath.Clean(res) {
			t.Fatalf("canonical form is not cleaned: %q", res)
		}
		for _, segment := range strings.Split(res, string(filepath.Separator)) {
			if segment == ".." {
				t.Fatalf("canonical form contains traversal segment: %q", res)
			}
		}
		again, err := c.CanonicalLocalURI(res)
		if err != nil || again != res {
			t.Fatalf("canonicalization is not a fixed point: %q -> %q (err=%v)", res, again, err)
		}
	})
}
