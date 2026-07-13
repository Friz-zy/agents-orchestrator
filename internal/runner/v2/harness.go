package v2

import (
	"context"
)

type AgentHarness interface {
	Prepare(ctx context.Context, req *HarnessPrepareRequest) (*HarnessInvocation, error)
	ResultCollectors() []ResultCollector
}

type HarnessPrepareRequest struct {
	TaskID           string
	SessionID        string
	ProjectID        string
	WorktreePath     string
	Prompt           string
	AgentProfileRef  string
	CLIProfileRef    string
	Mode             string
	ConfigSnapshotID string
	RunnerEnv        map[string]string
}

type HarnessInvocation struct {
	Command      []string
	Env          map[string]string
	Workdir      string
	ResultPath   string
	LogPath      string
	ConfigRefs   []string
	ConfigHashes []string
}

type ResultCollector interface {
	Collect(ctx context.Context, session *Session, invocation *HarnessInvocation) (*SessionResultData, error)
}

type SessionResultData struct {
	Status     string
	Summary    string
	ExitCode   *int
	ResultType string
	RawData    string
}

type SessionResult struct {
	ID            string
	SessionID     string
	ProjectID     string
	CollectorType string
	Status        string
	Summary       string
	ResultData    string
	ExitCode      *int
}
