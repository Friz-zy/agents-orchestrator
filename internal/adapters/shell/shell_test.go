package shell

import (
	"context"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

func TestRunnerUsesArgvAllowlistAndTimeout(t *testing.T) {
	r := New()
	var output strings.Builder
	result, err := r.Run(context.Background(), ports.RunRequest{Argv: []string{"/bin/sh", "-c", "printf '%s' \"$ONLY-$HOME\""}, Dir: t.TempDir(), Environment: []string{"ONLY=present"}, Timeout: time.Second, OnLog: func(_ string, b []byte) error { output.Write(b); return nil }})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 0 || output.String() != "present-" {
		t.Fatalf("unexpected result=%+v output=%q", result, output.String())
	}
	started := make(chan domain.SessionRuntime, 1)
	done := make(chan ports.RunResult, 1)
	go func() {
		res, err := r.Run(context.Background(), ports.RunRequest{Argv: []string{"/bin/sh", "-c", "sleep 10 & wait"}, Dir: t.TempDir(), Timeout: 10 * time.Second, OnStarted: func(rt domain.SessionRuntime) error { started <- rt; return nil }})
		if err != nil {
			t.Errorf("run: %v", err)
		}
		done <- res
	}()
	rt := <-started
	if err := r.Cancel(context.Background(), rt); err != nil {
		t.Fatal(err)
	}
	select {
	case res := <-done:
		if !res.Canceled && res.ExitCode == 0 {
			t.Fatalf("cancel did not stop process: %+v", res)
		}
	case <-time.After(6 * time.Second):
		t.Fatal("process group did not stop")
	}
}

func TestRunnerTimeoutKillsEntireProcessGroup(t *testing.T) {
	r := New()
	r.cancelGrace = 20 * time.Millisecond
	var output strings.Builder
	result, err := r.Run(context.Background(), ports.RunRequest{
		Argv:    []string{"/bin/sh", "-c", "sh -c 'trap " + `""` + " TERM; while :; do sleep 1; done' & child=$!; printf '%s' \"$child\"; wait"},
		Dir:     t.TempDir(),
		Timeout: 100 * time.Millisecond,
		OnLog: func(_ string, b []byte) error {
			output.Write(b)
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.TimedOut {
		t.Fatalf("result=%+v, want timeout", result)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(output.String()))
	if err != nil || pid <= 0 {
		t.Fatalf("child pid output=%q err=%v", output.String(), err)
	}
	deadline := time.Now().Add(time.Second)
	for {
		err = syscall.Kill(pid, 0)
		if err == syscall.ESRCH {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timeout left child process %d alive: %v", pid, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestRunnerRejectsReusedPIDIdentityForCancel(t *testing.T) {
	r := New()
	started := make(chan domain.SessionRuntime, 1)
	done := make(chan struct{})
	go func() {
		_, _ = r.Run(context.Background(), ports.RunRequest{Argv: []string{"/bin/sh", "-c", "sleep 10"}, Dir: t.TempDir(), Timeout: 10 * time.Second, OnStarted: func(rt domain.SessionRuntime) error {
			started <- rt
			return nil
		}})
		close(done)
	}()
	runtime := <-started
	stale := runtime
	stale.ProcessIdentity = "linux-starttime:reused"
	if r.IsRunning(stale) {
		t.Fatal("reused identity accepted as running")
	}
	if err := r.Cancel(context.Background(), stale); err != nil {
		t.Fatal(err)
	}
	if !r.IsRunning(runtime) {
		t.Fatal("stale cancel signalled the original process")
	}
	if err := r.Cancel(context.Background(), runtime); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("verified process did not stop")
	}
}
