package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/rzv/agents-orchestrator/internal/config"
	"github.com/rzv/agents-orchestrator/internal/manifest"
)

type Command struct {
	Line string
	Dir  string
	Env  []string
}

type CommandResult struct {
	PID      int
	ExitCode int
}

type Process interface {
	PID() int
	Wait() (CommandResult, error)
}

type CommandExecutor interface {
	Execute(ctx context.Context, cmd Command) (CommandResult, error)
	Start(ctx context.Context, cmd Command) (Process, error)
}

type RunOptions struct {
	TaskFile string
	LocksDir string
	LogsDir  string
	TmpDir   string
	Executor CommandExecutor
	Now      func() time.Time
}

type shellExecutor struct{}

func (shellExecutor) Execute(ctx context.Context, cmd Command) (CommandResult, error) {
	proc, err := shellExecutor{}.Start(ctx, cmd)
	if err != nil {
		return CommandResult{}, err
	}
	return proc.Wait()
}

func (shellExecutor) Start(ctx context.Context, cmd Command) (Process, error) {
	name, args := shellCommand(cmd.Line)
	command := exec.CommandContext(ctx, name, args...)
	command.Dir = cmd.Dir
	command.Env = append(os.Environ(), cmd.Env...)
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr

	if err := command.Start(); err != nil {
		return nil, err
	}
	return shellProcess{command: command}, nil

}

type shellProcess struct {
	command *exec.Cmd
}

func (p shellProcess) PID() int {
	return p.command.Process.Pid
}

func (p shellProcess) Wait() (CommandResult, error) {
	err := p.command.Wait()
	return CommandResult{PID: p.PID(), ExitCode: exitCode(err)}, err
}

func Run(ctx context.Context, task *manifest.Task, role *config.Role, runner *config.Runner, opts RunOptions) error {
	if task == nil {
		return fmt.Errorf("task is required")
	}
	if role == nil {
		return fmt.Errorf("role is required")
	}
	if runner == nil {
		return fmt.Errorf("runner is required")
	}
	if runner.Completion.Mode != "" && runner.Completion.Mode != "direct_cli" {
		return fmt.Errorf("unsupported completion mode %q", runner.Completion.Mode)
	}

	now := opts.Now
	if now == nil {
		now = time.Now
	}
	executor := opts.Executor
	if executor == nil {
		executor = shellExecutor{}
	}

	startedAt := now().UTC()
	sessionID := fmt.Sprintf("%s-%d", runner.Name, startedAt.UnixNano())
	paths := defaultRunPaths(task.ID, role.Name, sessionID, opts)
	vars := TemplateVars{
		TaskID:       task.ID,
		Title:        task.Title,
		Type:         task.Type,
		Priority:     task.Priority,
		Role:         role.Name,
		WorktreePath: task.WorktreePath,
		Branch:       task.Branch,
		TaskFile:     paths.taskFile,
		PromptFile:   paths.promptFile,
		LogFile:      paths.logFile,
		SessionID:    sessionID,
	}
	env := directCLIEnv(task, role.Name, paths.taskFile)

	if err := os.MkdirAll(filepath.Dir(paths.promptFile), 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(paths.logFile), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(paths.promptFile, nil, 0o600); err != nil {
		return err
	}

	for _, line := range []string{runner.Setup, role.Setup} {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if _, err := executor.Execute(ctx, Command{Line: RenderTemplate(line, vars), Dir: task.WorktreePath, Env: env}); err != nil {
			appendSession(task, role.Name, runner.Name, sessionID, 0, startedAt, now().UTC(), "failed", 1, paths.logFile)
			return err
		}
	}

	runLine := strings.TrimSpace(runner.Run)
	if runLine == "" {
		appendSession(task, role.Name, runner.Name, sessionID, 0, startedAt, now().UTC(), "failed", 1, paths.logFile)
		return errors.New("runner run command is required")
	}
	proc, err := executor.Start(ctx, Command{Line: RenderTemplate(runLine, vars), Dir: task.WorktreePath, Env: env})
	if err != nil {
		appendSession(task, role.Name, runner.Name, sessionID, 0, startedAt, now().UTC(), "failed", 1, paths.logFile)
		return err
	}
	pid := proc.PID()
	if pid <= 0 {
		pid = os.Getpid()
	}
	lock := Lock{TaskID: task.ID, Role: role.Name, SessionID: sessionID, Runner: runner.Name, PID: pid, StartedAt: startedAt}
	if err := WriteLock(paths.lockFile, lock); err != nil {
		return err
	}
	defer RemoveLock(paths.lockFile)

	lastResult, runErr := proc.Wait()
	if lastResult.PID == 0 {
		lastResult.PID = pid
	}

	status := "completed"
	if runErr != nil || lastResult.ExitCode != 0 {
		status = "failed"
	}
	appendSession(task, role.Name, runner.Name, sessionID, lastResult.PID, startedAt, now().UTC(), status, lastResult.ExitCode, paths.logFile)

	if paths.taskFile != "" {
		if err := manifest.Write(task, paths.taskFile); err != nil {
			return err
		}
	}
	return runErr
}

func appendSession(task *manifest.Task, role, runnerName, sessionID string, pid int, startedAt, completedAt time.Time, status string, exitCode int, logFile string) {
	manifest.AppendSession(task, manifest.AgentSession{
		Role:        role,
		SessionID:   sessionID,
		Runner:      runnerName,
		PID:         pid,
		StartedAt:   startedAt,
		CompletedAt: completedAt,
		Status:      status,
		ExitCode:    exitCode,
		Log:         logFile,
	})
}

type runPaths struct {
	taskFile   string
	lockFile   string
	logFile    string
	promptFile string
}

func defaultRunPaths(taskID, role, sessionID string, opts RunOptions) runPaths {
	taskFile := opts.TaskFile
	if taskFile == "" {
		taskFile = taskID + ".yaml"
	}
	locksDir := opts.LocksDir
	if locksDir == "" {
		locksDir = filepath.Join(".agents", "locks")
	}
	logsDir := opts.LogsDir
	if logsDir == "" {
		logsDir = filepath.Join(".agents", "logs")
	}
	tmpDir := opts.TmpDir
	if tmpDir == "" {
		tmpDir = filepath.Join(".agents", "tmp")
	}

	return runPaths{
		taskFile:   taskFile,
		lockFile:   filepath.Join(locksDir, taskID+".lock"),
		logFile:    filepath.Join(logsDir, taskID, sessionID+".log"),
		promptFile: filepath.Join(tmpDir, taskID+"-"+role+"-"+sessionID+".md"),
	}
}

func directCLIEnv(task *manifest.Task, role, taskFile string) []string {
	return []string{
		"COMPLETE_CMD=agents complete " + taskFile + " " + role,
		"FAIL_CMD=agents fail " + taskFile + " " + role,
		"NEED_HUMAN_CMD=agents complete " + taskFile + " " + role + " needs_human",
		"TASK_ID=" + task.ID,
		"TASK_FILE=" + taskFile,
		"TASK_WORKTREE=" + task.WorktreePath,
		"AGENT_ROLE=" + role,
	}
}

func shellCommand(line string) (string, []string) {
	if runtime.GOOS == "windows" {
		return "cmd", []string{"/C", line}
	}
	return "sh", []string{"-c", line}
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	return 1
}
