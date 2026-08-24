package domain

import (
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
)

// Sentinel validation errors. Adapters and the application layer wrap these to
// produce clear, non-secret-bearing messages.
var (
	// ErrEmptyID is returned when a required identifier is empty.
	ErrEmptyID = errors.New("domain: id must not be empty")
	// ErrEmptyName is returned when a required display name is empty.
	ErrEmptyName = errors.New("domain: name must not be empty")
	// ErrEmptyTitle is returned when a task title is empty.
	ErrEmptyTitle = errors.New("domain: task title must not be empty")
	// ErrEmptyURI is returned when a resource URI is empty.
	ErrEmptyURI = errors.New("domain: resource uri must not be empty")
	// ErrRelativeLocalURI is returned when a local resource URI is not absolute.
	ErrRelativeLocalURI = errors.New("domain: local resource uri must be canonical absolute (relative paths are resolved at registration, never stored)")
)

// maxNameLen bounds display names and titles to keep audit/detail bounded.
const maxNameLen = 512

// ValidateProject checks project invariants. A project must have a non-empty id
// and a non-empty name; the description is free-form but bounded.
func ValidateProject(p Project) error {
	if p.ID == "" {
		return ErrEmptyID
	}
	if strings.TrimSpace(p.Name) == "" {
		return ErrEmptyName
	}
	if len(p.Name) > maxNameLen {
		return fmt.Errorf("domain: project name exceeds %d characters", maxNameLen)
	}
	if len(p.Description) > maxNameLen {
		return fmt.Errorf("domain: project description exceeds %d characters", maxNameLen)
	}
	return nil
}

// ValidateResource checks resource invariants. The URI must be non-empty and,
// for local_dir resources, canonical-absolute (ADR-009). Remote/git/mcp/data
// resources accept any non-empty URI; remote git URIs are normalized by the
// application, not here.
func ValidateResource(r Resource) error {
	if r.ID == "" {
		return ErrEmptyID
	}
	if r.ProjectID == "" {
		return ErrEmptyID
	}
	if strings.TrimSpace(r.Name) == "" {
		return ErrEmptyName
	}
	if r.URI == "" {
		return ErrEmptyURI
	}
	if !isValidResourceType(r.Type) {
		return fmt.Errorf("domain: unsupported resource type %q", r.Type)
	}
	if (r.Type == ResourceTypeLocalDir || (r.Type == ResourceTypeGitRepo && !IsRemoteURI(r.URI))) && !filepath.IsAbs(r.URI) {
		// A local_dir resource must store a canonical absolute path. Relative
		// inputs are resolved to absolute at registration by the application
		// (PathCanonicalizer); a non-absolute URI here means canonicalization
		// was bypassed and is rejected (plan 005 §4.1: no relative path at
		// execution time).
		return ErrRelativeLocalURI
	}
	return nil
}

// isValidResourceType reports whether t is a known v1 resource type.
func isValidResourceType(t ResourceType) bool {
	switch t {
	case ResourceTypeLocalDir, ResourceTypeGitRepo, ResourceTypeMCP, ResourceTypeDataSource:
		return true
	}
	return false
}

// IsRemoteURI reports whether uri is an explicit remote URI (scheme present and
// not file:). Used to decide whether a resource URI is remote vs. local.
func IsRemoteURI(uri string) bool {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme == "" {
		return false
	}
	return u.Scheme != "file"
}

// ValidateTask checks task invariants. A task must reference an existing
// project, have a non-empty title, and start in the triage state.
func ValidateTask(t Task) error {
	if t.ID == "" {
		return ErrEmptyID
	}
	if t.ProjectID == "" {
		return ErrEmptyID
	}
	if strings.TrimSpace(t.Title) == "" {
		return ErrEmptyTitle
	}
	if len(t.Title) > maxNameLen {
		return fmt.Errorf("domain: task title exceeds %d characters", maxNameLen)
	}
	if !isValidTaskStatus(t.Status) {
		return fmt.Errorf("domain: invalid task status %q", t.Status)
	}
	return nil
}

// isValidTaskStatus reports whether s is a known v1 task status.
func isValidTaskStatus(s TaskStatus) bool {
	switch s {
	case TaskStatusTriage, TaskStatusReady, TaskStatusRunning, TaskStatusReview,
		TaskStatusBlocked, TaskStatusDone, TaskStatusCanceled:
		return true
	}
	return false
}

// ValidateSession checks session invariants. A session must reference existing
// task and project and carry a known runner type + status.
func ValidateSession(s Session) error {
	if s.ID == "" {
		return ErrEmptyID
	}
	if s.TaskID == "" {
		return ErrEmptyID
	}
	if s.ProjectID == "" {
		return ErrEmptyID
	}
	if !isValidRunnerType(s.RunnerType) {
		return fmt.Errorf("domain: invalid runner type %q", s.RunnerType)
	}
	if !isValidSessionStatus(s.Status) {
		return fmt.Errorf("domain: invalid session status %q", s.Status)
	}
	// A retry session must reference a non-empty predecessor.
	if s.PredecessorID != nil && *s.PredecessorID == "" {
		return errors.New("domain: predecessor id must not be empty when set")
	}
	return nil
}

// isValidRunnerType reports whether t is a known v1 runner type.
func isValidRunnerType(t RunnerType) bool {
	switch t {
	case RunnerTypeShell, RunnerTypeTmux, RunnerTypeContainer:
		return true
	}
	return false
}

// isValidSessionStatus reports whether s is a known v1 session status.
func isValidSessionStatus(s SessionStatus) bool {
	switch s {
	case SessionStatusCreated, SessionStatusWaitingApproval, SessionStatusQueued,
		SessionStatusStarting, SessionStatusRunning, SessionStatusSucceeded,
		SessionStatusFailed, SessionStatusTimedOut, SessionStatusCanceled:
		return true
	}
	return false
}

// CanRetry reports whether a session in status s may serve as the predecessor
// of a retry attempt. Only terminal sessions can be retried (ADR-007).
func CanRetry(s SessionStatus) bool {
	return IsSessionTerminal(s)
}
