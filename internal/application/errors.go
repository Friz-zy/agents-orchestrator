package application

import "errors"

// Sentinel errors shared across use cases. They let the CLI/transport layer map
// outcomes to user-facing messages without inspecting adapter internals.
var (
	// ErrProjectNotFound is returned when a project id does not resolve.
	ErrProjectNotFound = errors.New("application: project not found")
	// ErrSessionNotFound is returned when a session id does not resolve.
	ErrSessionNotFound = errors.New("application: session not found")
	// ErrTaskNotFound is returned when a task id does not resolve.
	ErrTaskNotFound = errors.New("application: task not found")
)
