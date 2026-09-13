package application

import (
	"context"
	"strings"
	"testing"

	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

type contractTestRunner struct {
	network, userNS string
	containerPort   int
	hostPort        int
}

func (r contractTestRunner) Type() domain.RunnerType { return domain.RunnerTypeContainer }
func (r contractTestRunner) Run(context.Context, ports.RunRequest) (ports.RunResult, error) {
	return ports.RunResult{}, nil
}
func (r contractTestRunner) Cancel(context.Context, domain.SessionRuntime) error { return nil }
func (r contractTestRunner) IsRunning(domain.SessionRuntime) bool                { return false }
func (r contractTestRunner) Image() string {
	return "sandbox@sha256:1111111111111111111111111111111111111111111111111111111111111111"
}
func (r contractTestRunner) NetworkMode() string   { return r.network }
func (r contractTestRunner) UserNSMode() string    { return r.userNS }
func (r contractTestRunner) AgentAPIPort() int     { return r.containerPort }
func (r contractTestRunner) AgentAPIHostPort() int { return r.hostPort }

func TestRecordContainerRuntimeMetadataUsesEffectiveContract(t *testing.T) {
	in := StartSessionInput{ToolMetadata: map[string]string{}}
	runner := contractTestRunner{network: "bridge", userNS: "host", containerPort: 3284, hostPort: 43284}
	if err := recordContainerRuntimeMetadata(&in, runner); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{
		domain.ToolMetadataNetworkMode:      "bridge",
		domain.ToolMetadataUserNSMode:       "host",
		domain.ToolMetadataAgentAPIPort:     "3284",
		domain.ToolMetadataAgentAPIHostPort: "43284",
		domain.ToolMetadataProtocol:         "coder-agentapi",
	} {
		if got := in.ToolMetadata[key]; got != want {
			t.Fatalf("metadata[%q] = %q, want %q", key, got, want)
		}
	}
}

func TestValidateSnapshotRunnerContractRejectsNetworkDrift(t *testing.T) {
	runner := contractTestRunner{network: "host", userNS: "host", containerPort: 3284, hostPort: 3284}
	snapshot := domain.ExecutionSnapshot{
		RunnerType: domain.RunnerTypeContainer,
		ToolMetadata: map[string]string{
			domain.ToolMetadataContainerImage:   "sandbox@sha256:1111111111111111111111111111111111111111111111111111111111111111",
			domain.ToolMetadataNetworkMode:      "bridge",
			domain.ToolMetadataUserNSMode:       "host",
			domain.ToolMetadataAgentAPIPort:     "3284",
			domain.ToolMetadataAgentAPIHostPort: "3284",
		},
	}
	if _, err := validateSnapshotRunnerContract(runner, snapshot); err == nil {
		t.Fatal("snapshot accepted after effective network mode changed")
	}
}

func TestRecordContainerRuntimeMetadataRejectsHostPortDrift(t *testing.T) {
	in := StartSessionInput{ToolMetadata: map[string]string{}}
	runner := contractTestRunner{network: "host", userNS: "host", containerPort: 3284, hostPort: 43284}
	if err := recordContainerRuntimeMetadata(&in, runner); err == nil || !strings.Contains(err.Error(), "must match") {
		t.Fatalf("host port drift was accepted: %v", err)
	}
}

func TestValidateSnapshotRunnerContractRejectsMutableImageIdentity(t *testing.T) {
	runner := contractTestRunner{network: "bridge", userNS: "host", containerPort: 3284, hostPort: 43284}
	snapshot := domain.ExecutionSnapshot{
		RunnerType: domain.RunnerTypeContainer,
		ToolMetadata: map[string]string{
			domain.ToolMetadataContainerImage: "sandbox:latest",
		},
	}
	if _, err := validateSnapshotRunnerContract(runner, snapshot); err == nil || !strings.Contains(err.Error(), "digest pinned") {
		t.Fatalf("mutable snapshot image was accepted: %v", err)
	}
}
