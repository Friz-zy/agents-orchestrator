package domain

import "testing"

func TestTaskTransitions(t *testing.T) {
	valid := []struct {
		from, to TaskStatus
	}{
		{TaskStatusTriage, TaskStatusReady},
		{TaskStatusReady, TaskStatusRunning},
		{TaskStatusRunning, TaskStatusReview},
		{TaskStatusReview, TaskStatusDone},
		{TaskStatusRunning, TaskStatusBlocked},
		{TaskStatusBlocked, TaskStatusReady},
		{TaskStatusReady, TaskStatusCanceled},
	}
	for _, tc := range valid {
		t.Run(string(tc.from)+"->"+string(tc.to), func(t *testing.T) {
			task := &Task{Status: tc.from}
			if err := TransitionTask(task, tc.to); err != nil {
				t.Errorf("expected valid transition %s -> %s: %v", tc.from, tc.to, err)
			}
			if task.Status != tc.to {
				t.Errorf("status = %s, want %s", task.Status, tc.to)
			}
		})
	}
}

func TestTaskForbiddenTransitions(t *testing.T) {
	forbidden := []struct {
		from, to TaskStatus
	}{
		// backlog state does not exist in v1; triage jumps to ready
		{TaskStatusTriage, TaskStatusRunning},
		{TaskStatusTriage, TaskStatusDone},
		{TaskStatusDone, TaskStatusReady},
		{TaskStatusDone, TaskStatusCanceled},
		{TaskStatusCanceled, TaskStatusReady},
		{TaskStatusReady, TaskStatusDone},
		{TaskStatusReview, TaskStatusBlocked},
	}
	for _, tc := range forbidden {
		t.Run(string(tc.from)+"->"+string(tc.to), func(t *testing.T) {
			task := &Task{Status: tc.from}
			if err := TransitionTask(task, tc.to); err == nil {
				t.Errorf("expected forbidden transition %s -> %s to fail", tc.from, tc.to)
			}
			if task.Status != tc.from {
				t.Errorf("status changed on failed transition: %s", task.Status)
			}
		})
	}
}

func TestSessionTransitions(t *testing.T) {
	valid := []struct {
		from, to SessionStatus
	}{
		// v1 introduces 'created'; waiting_for_input is removed.
		{SessionStatusCreated, SessionStatusWaitingApproval},
		{SessionStatusCreated, SessionStatusQueued},
		{SessionStatusWaitingApproval, SessionStatusQueued},
		{SessionStatusQueued, SessionStatusStarting},
		{SessionStatusStarting, SessionStatusRunning},
		{SessionStatusRunning, SessionStatusSucceeded},
		{SessionStatusRunning, SessionStatusFailed},
		{SessionStatusRunning, SessionStatusTimedOut},
		// canceled before launch: queued -> canceled
		{SessionStatusQueued, SessionStatusCanceled},
		{SessionStatusStarting, SessionStatusCanceled},
		{SessionStatusRunning, SessionStatusCanceled},
	}
	for _, tc := range valid {
		t.Run(string(tc.from)+"->"+string(tc.to), func(t *testing.T) {
			s := &Session{Status: tc.from}
			if err := TransitionSession(s, tc.to); err != nil {
				t.Errorf("expected valid transition %s -> %s: %v", tc.from, tc.to, err)
			}
		})
	}
}

func TestSessionForbiddenTransitions(t *testing.T) {
	forbidden := []struct {
		from, to SessionStatus
	}{
		// waiting_for_input does not exist in v1
		{SessionStatusRunning, SessionStatusWaitingApproval},
		{SessionStatusSucceeded, SessionStatusRunning},
		{SessionStatusFailed, SessionStatusRunning},
		{SessionStatusCanceled, SessionStatusRunning},
		// cannot jump from created directly to running
		{SessionStatusCreated, SessionStatusRunning},
		{SessionStatusCreated, SessionStatusStarting},
		// terminal states do not transition
		{SessionStatusTimedOut, SessionStatusRunning},
	}
	for _, tc := range forbidden {
		t.Run(string(tc.from)+"->"+string(tc.to), func(t *testing.T) {
			s := &Session{Status: tc.from}
			if err := TransitionSession(s, tc.to); err == nil {
				t.Errorf("expected forbidden transition %s -> %s to fail", tc.from, tc.to)
			}
		})
	}
}

func TestIsTerminal(t *testing.T) {
	for _, s := range []TaskStatus{TaskStatusDone, TaskStatusCanceled} {
		if !IsTaskTerminal(s) {
			t.Errorf("task %s should be terminal", s)
		}
	}
	for _, s := range []SessionStatus{SessionStatusSucceeded, SessionStatusFailed, SessionStatusTimedOut, SessionStatusCanceled} {
		if !IsSessionTerminal(s) {
			t.Errorf("session %s should be terminal", s)
		}
	}
	for _, s := range []SessionStatus{SessionStatusCreated, SessionStatusQueued, SessionStatusRunning} {
		if IsSessionTerminal(s) {
			t.Errorf("session %s should NOT be terminal", s)
		}
	}
}

func TestRequiresApproval(t *testing.T) {
	if !RequiresApproval(SessionStatusWaitingApproval) {
		t.Error("waiting_approval should require approval")
	}
	if RequiresApproval(SessionStatusQueued) {
		t.Error("queued should not require approval")
	}
}
