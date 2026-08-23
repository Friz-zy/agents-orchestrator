package domain

import (
	"testing"
)

func TestValidateProject(t *testing.T) {
	for _, tc := range []struct {
		name    string
		p       Project
		wantErr bool
	}{
		{"valid", Project{ID: "p1", Name: "Demo"}, false},
		{"empty id", Project{ID: "", Name: "Demo"}, true},
		{"empty name", Project{ID: "p1", Name: "   "}, true},
		{"name ok", Project{ID: "p1", Name: "Demo", Description: "d"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateProject(tc.p)
			if tc.wantErr && err == nil {
				t.Fatalf("expected error, got nil")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestValidateResourceRejectsNonAbsoluteLocal(t *testing.T) {
	// A local_dir resource must store a canonical absolute path. A relative
	// URI is rejected (canonical-path rejection invariant, ADR-009).
	r := Resource{ID: "r1", ProjectID: "p1", Type: ResourceTypeLocalDir, Name: "demo", URI: "relative/path"}
	if err := ValidateResource(r); err != ErrRelativeLocalURI {
		t.Fatalf("expected ErrRelativeLocalURI, got %v", err)
	}

	// An absolute local path is accepted.
	r.URI = "/abs/canonical/path"
	if err := ValidateResource(r); err != nil {
		t.Fatalf("expected valid absolute local resource, got %v", err)
	}
}

func TestValidateResource(t *testing.T) {
	for _, tc := range []struct {
		name    string
		r       Resource
		wantErr bool
	}{
		{"valid local", Resource{ID: "r1", ProjectID: "p1", Type: ResourceTypeLocalDir, Name: "d", URI: "/x"}, false},
		{"valid git", Resource{ID: "r1", ProjectID: "p1", Type: ResourceTypeGitRepo, Name: "d", URI: "https://x/y"}, false},
		{"empty uri", Resource{ID: "r1", ProjectID: "p1", Type: ResourceTypeGitRepo, Name: "d", URI: ""}, true},
		{"bad type", Resource{ID: "r1", ProjectID: "p1", Type: "bogus", Name: "d", URI: "/x"}, true},
		{"empty name", Resource{ID: "r1", ProjectID: "p1", Type: ResourceTypeGitRepo, Name: "", URI: "/x"}, true},
		{"no project", Resource{ID: "r1", ProjectID: "", Type: ResourceTypeGitRepo, Name: "d", URI: "/x"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateResource(tc.r)
			if tc.wantErr && err == nil {
				t.Fatalf("expected error, got nil")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestValidateTask(t *testing.T) {
	for _, tc := range []struct {
		name    string
		t       Task
		wantErr bool
	}{
		{"valid triage", Task{ID: "t1", ProjectID: "p1", Title: "Do thing", Status: TaskStatusTriage}, false},
		{"empty title", Task{ID: "t1", ProjectID: "p1", Title: "  ", Status: TaskStatusTriage}, true},
		{"bad status", Task{ID: "t1", ProjectID: "p1", Title: "x", Status: "backlog"}, true},
		{"no project", Task{ID: "t1", ProjectID: "", Title: "x", Status: TaskStatusTriage}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateTask(tc.t)
			if tc.wantErr && err == nil {
				t.Fatalf("expected error, got nil")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestValidateSession(t *testing.T) {
	pred := ID("sess_old")
	for _, tc := range []struct {
		name    string
		s       Session
		wantErr bool
	}{
		{"valid queued", Session{ID: "s1", TaskID: "t1", ProjectID: "p1", RunnerType: RunnerTypeShell, Status: SessionStatusQueued}, false},
		{"bad runner", Session{ID: "s1", TaskID: "t1", ProjectID: "p1", RunnerType: "docker", Status: SessionStatusQueued}, true},
		{"bad status", Session{ID: "s1", TaskID: "t1", ProjectID: "p1", RunnerType: RunnerTypeShell, Status: "waiting_for_input"}, true},
		{"empty predecessor", Session{ID: "s1", TaskID: "t1", ProjectID: "p1", RunnerType: RunnerTypeShell, Status: SessionStatusQueued, PredecessorID: ptrID("")}, true},
		{"valid predecessor", Session{ID: "s1", TaskID: "t1", ProjectID: "p1", RunnerType: RunnerTypeShell, Status: SessionStatusQueued, PredecessorID: &pred}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateSession(tc.s)
			if tc.wantErr && err == nil {
				t.Fatalf("expected error, got nil")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func ptrID(s string) *ID { id := ID(s); return &id }

func TestCanRetry(t *testing.T) {
	for _, s := range []SessionStatus{SessionStatusSucceeded, SessionStatusFailed, SessionStatusTimedOut, SessionStatusCanceled} {
		if !CanRetry(s) {
			t.Errorf("terminal %s should be retryable", s)
		}
	}
	for _, s := range []SessionStatus{SessionStatusCreated, SessionStatusQueued, SessionStatusRunning} {
		if CanRetry(s) {
			t.Errorf("non-terminal %s should NOT be retryable", s)
		}
	}
}

func TestIsRemoteURI(t *testing.T) {
	for uri, want := range map[string]bool{
		"https://example.com/x": true,
		"git@github.com:x/y":    false, // no scheme before host (git@...) -> parsed scheme empty
		"ssh://host/path":       true,
		"file:///abs/path":      false,
		"/abs/local":            false,
		"relative/path":         false,
	} {
		if got := IsRemoteURI(uri); got != want {
			t.Errorf("IsRemoteURI(%q) = %v, want %v", uri, got, want)
		}
	}
}
