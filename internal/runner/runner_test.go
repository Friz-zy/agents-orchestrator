package runner

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/rzv/agents-orchestrator/internal/config"
	"github.com/rzv/agents-orchestrator/internal/manifest"
)

type fakeExecutor struct {
	commands []Command
	result   CommandResult
	err      error
	startErr error
	process  *fakeProcess
}

func (f *fakeExecutor) Execute(_ context.Context, cmd Command) (CommandResult, error) {
	f.commands = append(f.commands, cmd)
	return f.result, f.err
}

func (f *fakeExecutor) Start(_ context.Context, cmd Command) (Process, error) {
	f.commands = append(f.commands, cmd)
	if f.startErr != nil {
		return nil, f.startErr
	}
	if f.process != nil {
		return f.process, nil
	}
	pid := f.result.PID
	if pid == 0 {
		pid = 456
	}
	return &fakeProcess{pid: pid, result: f.result, err: f.err}, nil
}

type fakeProcess struct {
	pid    int
	result CommandResult
	err    error
	onWait func()
}

func (p *fakeProcess) PID() int {
	return p.pid
}

func (p *fakeProcess) Wait() (CommandResult, error) {
	if p.onWait != nil {
		p.onWait()
	}
	if p.result.PID == 0 {
		p.result.PID = p.pid
	}
	return p.result, p.err
}

func TestRenderTemplateReplacesVariables(t *testing.T) {
	vars := TemplateVars{
		TaskID:       "TASK-001",
		Title:        "Add auth",
		Type:         "feature",
		Priority:     "high",
		Role:         "coder",
		WorktreePath: "/repo/.worktrees/TASK-001",
		Branch:       "task/TASK-001",
		TaskFile:     "/repo/.agents/tasks/coder/TASK-001.yaml",
		PromptFile:   "/repo/.agents/tmp/TASK-001-coder.md",
		LogFile:      "/repo/.agents/logs/TASK-001/coder.log",
		SessionID:    "session-1",
	}

	got := RenderTemplate("{{task_id}} {{title}} {{type}} {{priority}} {{role}} {{worktree_path}} {{branch}} {{task_file}} {{prompt_file}} {{log_file}} {{session_id}}", vars)
	want := "TASK-001 Add auth feature high coder /repo/.worktrees/TASK-001 task/TASK-001 /repo/.agents/tasks/coder/TASK-001.yaml /repo/.agents/tmp/TASK-001-coder.md /repo/.agents/logs/TASK-001/coder.log session-1"
	if got != want {
		t.Fatalf("RenderTemplate() = %q, want %q", got, want)
	}
}

func TestLockYAMLRoundTrip(t *testing.T) {
	tmp := t.TempDir()
	path := filepath.Join(tmp, "TASK-001.lock")
	startedAt := time.Date(2026, 5, 19, 12, 0, 0, 0, time.UTC)
	want := Lock{
		TaskID:    "TASK-001",
		Role:      "coder",
		SessionID: "fake-123",
		Runner:    "fake-runner",
		PID:       123,
		StartedAt: startedAt,
	}

	if err := WriteLock(path, want); err != nil {
		t.Fatalf("WriteLock() error = %v", err)
	}

	got, err := ReadLock(path)
	if err != nil {
		t.Fatalf("ReadLock() error = %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ReadLock() = %#v, want %#v", got, want)
	}

	if err := RemoveLock(path); err != nil {
		t.Fatalf("RemoveLock() error = %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("lock exists after RemoveLock(): %v", err)
	}
}

func TestRunDirectCLISetsEnvironment(t *testing.T) {
	tmp := t.TempDir()
	worktree := filepath.Join(tmp, "worktree")
	if err := os.Mkdir(worktree, 0o755); err != nil {
		t.Fatal(err)
	}
	taskFile := filepath.Join(tmp, "TASK-001.yaml")
	task := &manifest.Task{ID: "TASK-001", Title: "Add auth", Type: "feature", Priority: "high", CurrentRole: "coder", Branch: "task/TASK-001", WorktreePath: worktree}
	exec := &fakeExecutor{result: CommandResult{PID: 456, ExitCode: 0}}

	err := Run(context.Background(), task, &config.Role{Name: "coder"}, &config.Runner{Name: "fake", Run: "agent {{task_id}}", Completion: config.CompletionConfig{Mode: "direct_cli"}}, RunOptions{
		TaskFile: taskFile,
		LocksDir: filepath.Join(tmp, "locks"),
		LogsDir:  filepath.Join(tmp, "logs"),
		TmpDir:   filepath.Join(tmp, "tmp"),
		Executor: exec,
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if len(exec.commands) != 1 {
		t.Fatalf("executed %d commands, want 1", len(exec.commands))
	}

	env := envMap(exec.commands[0].Env)
	want := map[string]string{
		"COMPLETE_CMD":   "agents complete " + taskFile + " coder",
		"FAIL_CMD":       "agents fail " + taskFile + " coder",
		"NEED_HUMAN_CMD": "agents complete " + taskFile + " coder needs_human",
		"TASK_ID":        "TASK-001",
		"TASK_FILE":      taskFile,
		"TASK_WORKTREE":  worktree,
		"AGENT_ROLE":     "coder",
	}
	for key, value := range want {
		if env[key] != value {
			t.Fatalf("env[%s] = %q, want %q", key, env[key], value)
		}
	}
}

func TestRunSetupRunsBeforeRunInWorktreePath(t *testing.T) {
	tmp := t.TempDir()
	worktree := filepath.Join(tmp, "worktree")
	if err := os.Mkdir(worktree, 0o755); err != nil {
		t.Fatal(err)
	}
	exec := &fakeExecutor{result: CommandResult{PID: 456, ExitCode: 0}}
	task := &manifest.Task{ID: "TASK-001", CurrentRole: "coder", WorktreePath: worktree}

	err := Run(context.Background(), task, &config.Role{Name: "coder"}, &config.Runner{Name: "fake", Setup: "prepare", Run: "run", Completion: config.CompletionConfig{Mode: "direct_cli"}}, RunOptions{
		TaskFile: filepath.Join(tmp, "TASK-001.yaml"),
		LocksDir: filepath.Join(tmp, "locks"),
		LogsDir:  filepath.Join(tmp, "logs"),
		TmpDir:   filepath.Join(tmp, "tmp"),
		Executor: exec,
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if got, want := commandLines(exec.commands), []string{"prepare", "run"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("commands = %#v, want %#v", got, want)
	}
	for _, cmd := range exec.commands {
		if cmd.Dir != worktree {
			t.Fatalf("command dir = %q, want %q", cmd.Dir, worktree)
		}
	}
}

func TestRunRunnerSetupThenRoleSetupOrder(t *testing.T) {
	tmp := t.TempDir()
	worktree := filepath.Join(tmp, "worktree")
	if err := os.Mkdir(worktree, 0o755); err != nil {
		t.Fatal(err)
	}
	exec := &fakeExecutor{result: CommandResult{PID: 456, ExitCode: 0}}
	task := &manifest.Task{ID: "TASK-001", CurrentRole: "coder", WorktreePath: worktree}

	err := Run(context.Background(), task, &config.Role{Name: "coder", Setup: "role setup"}, &config.Runner{Name: "fake", Setup: "runner setup", Run: "run", Completion: config.CompletionConfig{Mode: "direct_cli"}}, RunOptions{
		TaskFile: filepath.Join(tmp, "TASK-001.yaml"),
		LocksDir: filepath.Join(tmp, "locks"),
		LogsDir:  filepath.Join(tmp, "logs"),
		TmpDir:   filepath.Join(tmp, "tmp"),
		Executor: exec,
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if got, want := commandLines(exec.commands), []string{"runner setup", "role setup", "run"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("commands = %#v, want %#v", got, want)
	}
}

func TestRunAppendsSessionOnExit(t *testing.T) {
	tmp := t.TempDir()
	worktree := filepath.Join(tmp, "worktree")
	if err := os.Mkdir(worktree, 0o755); err != nil {
		t.Fatal(err)
	}
	exec := &fakeExecutor{result: CommandResult{PID: 456, ExitCode: 7}}
	task := &manifest.Task{ID: "TASK-001", CurrentRole: "coder", WorktreePath: worktree}
	now := time.Date(2026, 5, 19, 12, 0, 0, 0, time.UTC)

	err := Run(context.Background(), task, &config.Role{Name: "coder"}, &config.Runner{Name: "fake", Run: "run", Completion: config.CompletionConfig{Mode: "direct_cli"}}, RunOptions{
		TaskFile: filepath.Join(tmp, "TASK-001.yaml"),
		LocksDir: filepath.Join(tmp, "locks"),
		LogsDir:  filepath.Join(tmp, "logs"),
		TmpDir:   filepath.Join(tmp, "tmp"),
		Executor: exec,
		Now:      func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if len(task.AgentSessions) != 1 {
		t.Fatalf("sessions = %d, want 1", len(task.AgentSessions))
	}
	session := task.AgentSessions[0]
	if session.Role != "coder" || session.Runner != "fake" || session.PID != 456 || session.ExitCode != 7 || session.Status != "failed" {
		t.Fatalf("session = %#v", session)
	}
	if session.StartedAt != now || session.CompletedAt != now {
		t.Fatalf("session timestamps = %s/%s, want %s", session.StartedAt, session.CompletedAt, now)
	}
}

func TestRunWritesLockBeforeWaitingForAgent(t *testing.T) {
	tmp := t.TempDir()
	worktree := filepath.Join(tmp, "worktree")
	if err := os.Mkdir(worktree, 0o755); err != nil {
		t.Fatal(err)
	}
	lockFile := filepath.Join(tmp, "locks", "TASK-001.lock")
	checked := false
	proc := &fakeProcess{
		pid:    789,
		result: CommandResult{PID: 789, ExitCode: 0},
		onWait: func() {
			lock, err := ReadLock(lockFile)
			if err != nil {
				t.Fatalf("lock should exist before Wait(): %v", err)
			}
			if lock.TaskID != "TASK-001" || lock.Role != "coder" || lock.Runner != "fake" || lock.PID != 789 {
				t.Fatalf("lock = %#v", lock)
			}
			checked = true
		},
	}
	exec := &fakeExecutor{process: proc}
	task := &manifest.Task{ID: "TASK-001", CurrentRole: "coder", WorktreePath: worktree}

	err := Run(context.Background(), task, &config.Role{Name: "coder"}, &config.Runner{Name: "fake", Run: "run", Completion: config.CompletionConfig{Mode: "direct_cli"}}, RunOptions{
		TaskFile: filepath.Join(tmp, "TASK-001.yaml"),
		LocksDir: filepath.Join(tmp, "locks"),
		LogsDir:  filepath.Join(tmp, "logs"),
		TmpDir:   filepath.Join(tmp, "tmp"),
		Executor: exec,
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if !checked {
		t.Fatal("fake process Wait was not called")
	}
	if _, err := os.Stat(lockFile); !os.IsNotExist(err) {
		t.Fatalf("lock should be removed after Run(), stat err = %v", err)
	}
}

func envMap(values []string) map[string]string {
	out := make(map[string]string, len(values))
	for _, value := range values {
		for i := 0; i < len(value); i++ {
			if value[i] == '=' {
				out[value[:i]] = value[i+1:]
				break
			}
		}
	}
	return out
}

func commandLines(commands []Command) []string {
	out := make([]string, 0, len(commands))
	for _, cmd := range commands {
		out = append(out, cmd.Line)
	}
	return out
}
