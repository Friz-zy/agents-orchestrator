package domain

import "fmt"

// taskTransitions defines the valid Task state machine (ADR-007):
//
//	triage -> ready -> running -> review -> done
//	                  |          |
//	                  v          v
//	                blocked    canceled
var taskTransitions = map[TaskStatus][]TaskStatus{
	TaskStatusTriage:  {TaskStatusReady, TaskStatusCanceled},
	TaskStatusReady:   {TaskStatusRunning, TaskStatusCanceled},
	TaskStatusRunning: {TaskStatusReview, TaskStatusBlocked, TaskStatusCanceled},
	TaskStatusReview:  {TaskStatusRunning, TaskStatusDone, TaskStatusCanceled},
	TaskStatusBlocked: {TaskStatusReady, TaskStatusCanceled},
}

// taskTerminal states never transition further.
var taskTerminal = map[TaskStatus]bool{
	TaskStatusDone:     true,
	TaskStatusCanceled: true,
}

// CanTransitionTask reports whether from -> to is a valid Task edge.
func CanTransitionTask(from, to TaskStatus) bool {
	if from == to {
		return true
	}
	if taskTerminal[from] {
		return false
	}
	for _, allowed := range taskTransitions[from] {
		if allowed == to {
			return true
		}
	}
	return false
}

// TransitionTask validates and applies a Task state transition, returning the
// new status or an error if the edge is not permitted.
func TransitionTask(task *Task, to TaskStatus) error {
	if !CanTransitionTask(task.Status, to) {
		return fmt.Errorf(errTaskInvalidTransition, task.Status, to)
	}
	task.Status = to
	return nil
}

// IsTaskTerminal reports whether the status is a terminal Task state.
func IsTaskTerminal(s TaskStatus) bool {
	return taskTerminal[s]
}

// sessionTransitions defines the valid Session state machine (ADR-007):
//
//	created -> waiting_approval -> queued -> starting -> running -> succeeded | failed | timed_out
//	                                  |          |          |
//	                                  +----------+-----------> canceled
var sessionTransitions = map[SessionStatus][]SessionStatus{
	SessionStatusCreated:         {SessionStatusWaitingApproval, SessionStatusQueued},
	SessionStatusWaitingApproval: {SessionStatusQueued, SessionStatusCanceled},
	SessionStatusQueued:          {SessionStatusStarting, SessionStatusCanceled},
	SessionStatusStarting:        {SessionStatusRunning, SessionStatusFailed, SessionStatusCanceled},
	SessionStatusRunning:         {SessionStatusSucceeded, SessionStatusFailed, SessionStatusTimedOut, SessionStatusCanceled},
}

// sessionTerminal states never transition further.
var sessionTerminal = map[SessionStatus]bool{
	SessionStatusSucceeded: true,
	SessionStatusFailed:    true,
	SessionStatusTimedOut:  true,
	SessionStatusCanceled:  true,
}

// CanTransitionSession reports whether from -> to is a valid Session edge.
func CanTransitionSession(from, to SessionStatus) bool {
	if from == to {
		return true
	}
	if sessionTerminal[from] {
		return false
	}
	for _, allowed := range sessionTransitions[from] {
		if allowed == to {
			return true
		}
	}
	return false
}

// TransitionSession validates and applies a Session state transition.
//
// A protected session (one that entered waiting_approval) cannot move to queued
// without an authorized approval decision. The approval gate itself is enforced
// in the application layer via an explicit Approval record; this function only
// validates the state-machine edge.
func TransitionSession(session *Session, to SessionStatus) error {
	if !CanTransitionSession(session.Status, to) {
		return fmt.Errorf(errSessionInvalidTransition, session.Status, to)
	}
	session.Status = to
	return nil
}

// IsSessionTerminal reports whether the status is a terminal Session state.
func IsSessionTerminal(s SessionStatus) bool {
	return sessionTerminal[s]
}

// RequiresApproval reports whether the session is in a state that blocks
// execution until an approval decision is recorded.
func RequiresApproval(s SessionStatus) bool {
	return s == SessionStatusWaitingApproval
}
