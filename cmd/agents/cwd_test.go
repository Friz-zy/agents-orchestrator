package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCurrentWorkingDirIgnoresSpoofedPWD(t *testing.T) {
	actual, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}
	actual, err = filepath.EvalSymlinks(actual)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PWD", filepath.Join(t.TempDir(), "attacker-selected"))

	got, err := currentWorkingDir()
	if err != nil {
		t.Fatal(err)
	}
	if got != filepath.Clean(actual) {
		t.Fatalf("current cwd = %q, want kernel cwd %q; PWD was trusted", got, actual)
	}
}

func TestCurrentWorkingDirIsCanonicalAndExisting(t *testing.T) {
	got, err := currentWorkingDir()
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(got) || filepath.Clean(got) != got {
		t.Fatalf("cwd is not canonical absolute: %q", got)
	}
	info, err := os.Stat(got)
	if err != nil || !info.IsDir() {
		t.Fatalf("cwd is not an existing directory: %q (%v)", got, err)
	}
}
