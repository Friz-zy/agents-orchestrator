package artifacts

import (
	"path/filepath"
	"strings"
	"testing"
)

// FuzzCleanRelative attacks artifact allowlist path validation with hostile
// input (plan 005 §6 fuzzing). On success the result must be a relative,
// cleaned, slash-normalized path without traversal segments that stays inside
// any worktree when joined, and canonicalization must be a fixed point.
func FuzzCleanRelative(f *testing.F) {
	f.Add("../../etc/passwd")
	f.Add("a/../../b")
	f.Add("/absolute/path")
	f.Add("sub/dir/file.txt")
	f.Add("./dot/./slash/")
	f.Add("..")
	f.Add(".")
	f.Add("")
	f.Add(" \t ")
	f.Add("file\x00name")

	f.Fuzz(func(t *testing.T, path string) {
		res, err := cleanRelative(path)
		if err != nil {
			return
		}
		if filepath.IsAbs(res) {
			t.Fatalf("accepted absolute result %q from %q", res, path)
		}
		if res == "." || res == ".." || strings.HasPrefix(res, "../") {
			t.Fatalf("accepted escaping result %q from %q", res, path)
		}
		if strings.Contains(res, "..") && !allowedDotDot(res) {
			t.Fatalf("result contains dot-dot segment: %q", res)
		}
		joined := filepath.Join(string(filepath.Separator), "worktree", filepath.FromSlash(res))
		root := filepath.Join(string(filepath.Separator), "worktree")
		if joined != root && !strings.HasPrefix(joined, root+string(filepath.Separator)) {
			t.Fatalf("joined path escapes worktree: %q -> %q", res, joined)
		}
		again, err := cleanRelative(res)
		if err != nil || again != res {
			t.Fatalf("not a fixed point: %q -> %q (err=%v)", res, again, err)
		}
	})
}

// allowedDotDot reports whether every dot-dot occurrence in res is part of a
// filename rather than a path segment; cleanRelative rejects segment escapes,
// so any surviving ".." must be embedded inside a name like "a..b".
func allowedDotDot(res string) bool {
	for _, segment := range strings.Split(res, "/") {
		if segment == ".." {
			return false
		}
	}
	return true
}
