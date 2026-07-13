package agentapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/storage"
	transv2 "github.com/rzv/agents-orchestrator/internal/transition/v2"
)

// fakeStore is a minimal in-memory store sufficient for the Agent API security
// tests. Only the methods exercised by the transition service are implemented.
type fakeStore struct {
	tasks     map[string]*domain.Task
	sessions  map[string]*domain.AgentSession
	approvals map[string]*domain.Approval
	events    []*domain.Event
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		tasks:     make(map[string]*domain.Task),
		sessions:  make(map[string]*domain.AgentSession),
		approvals: make(map[string]*domain.Approval),
	}
}

func (f *fakeStore) CreateTask(_ context.Context, t *domain.Task) error {
	f.tasks[t.ID] = t
	return nil
}
func (f *fakeStore) GetTask(_ context.Context, id string) (*domain.Task, error) {
	t, ok := f.tasks[id]
	if !ok {
		return nil, errors.New("not found")
	}
	return t, nil
}
func (f *fakeStore) ListTasks(context.Context, storage.TaskFilter) ([]*domain.Task, error) {
	return nil, nil
}
func (f *fakeStore) UpdateTask(_ context.Context, t *domain.Task) error {
	f.tasks[t.ID] = t
	return nil
}
func (f *fakeStore) UpdateTaskStatus(_ context.Context, id string, s domain.TaskStatus) error {
	if t, ok := f.tasks[id]; ok {
		t.Status = s
	}
	return nil
}
func (f *fakeStore) DeleteTask(_ context.Context, id string) error {
	delete(f.tasks, id)
	return nil
}

func (f *fakeStore) CreateTaskLink(context.Context, *domain.TaskLink) error { return nil }
func (f *fakeStore) GetTaskLink(context.Context, string) (*domain.TaskLink, error) {
	return nil, errors.New("not found")
}
func (f *fakeStore) ListTaskLinks(context.Context, string) ([]*domain.TaskLink, error) {
	return nil, nil
}
func (f *fakeStore) DeleteTaskLink(context.Context, string) error { return nil }

func (f *fakeStore) CreatePlan(context.Context, *domain.Plan) error { return nil }
func (f *fakeStore) GetPlan(context.Context, string) (*domain.Plan, error) {
	return nil, errors.New("not found")
}
func (f *fakeStore) ListPlans(context.Context, string) ([]*domain.Plan, error) { return nil, nil }
func (f *fakeStore) UpdatePlanStatus(context.Context, string, domain.PlanStatus) error {
	return nil
}
func (f *fakeStore) DeletePlan(context.Context, string) error { return nil }

func (f *fakeStore) CreateSession(_ context.Context, s *domain.AgentSession) error {
	f.sessions[s.ID] = s
	return nil
}
func (f *fakeStore) GetSession(_ context.Context, id string) (*domain.AgentSession, error) {
	s, ok := f.sessions[id]
	if !ok {
		return nil, errors.New("not found")
	}
	return s, nil
}
func (f *fakeStore) ListSessions(context.Context, storage.SessionFilter) ([]*domain.AgentSession, error) {
	return nil, nil
}
func (f *fakeStore) UpdateSession(_ context.Context, s *domain.AgentSession) error {
	f.sessions[s.ID] = s
	return nil
}
func (f *fakeStore) UpdateSessionStatus(_ context.Context, id string, s domain.SessionStatus) error {
	if sess, ok := f.sessions[id]; ok {
		sess.Status = s
	}
	return nil
}
func (f *fakeStore) DeleteSession(_ context.Context, id string) error {
	delete(f.sessions, id)
	return nil
}

func (f *fakeStore) CreateApproval(_ context.Context, a *domain.Approval) error {
	f.approvals[a.ID] = a
	return nil
}
func (f *fakeStore) GetApproval(_ context.Context, id string) (*domain.Approval, error) {
	a, ok := f.approvals[id]
	if !ok {
		return nil, errors.New("not found")
	}
	return a, nil
}
func (f *fakeStore) ListApprovals(context.Context, storage.ApprovalFilter) ([]*domain.Approval, error) {
	return nil, nil
}
func (f *fakeStore) UpdateApproval(_ context.Context, a *domain.Approval) error {
	f.approvals[a.ID] = a
	return nil
}
func (f *fakeStore) DeleteApproval(_ context.Context, id string) error {
	delete(f.approvals, id)
	return nil
}

func (f *fakeStore) CreateArtifact(context.Context, *domain.Artifact) error { return nil }
func (f *fakeStore) GetArtifact(context.Context, string) (*domain.Artifact, error) {
	return nil, errors.New("not found")
}
func (f *fakeStore) ListArtifacts(context.Context, storage.ArtifactFilter) ([]*domain.Artifact, error) {
	return nil, nil
}
func (f *fakeStore) DeleteArtifact(context.Context, string) error { return nil }

func (f *fakeStore) AppendEvent(_ context.Context, e *domain.Event) error {
	f.events = append(f.events, e)
	return nil
}
func (f *fakeStore) ListEvents(context.Context, storage.EventFilter) ([]*domain.Event, error) {
	return f.events, nil
}
func (f *fakeStore) GetLastEventHash(context.Context) (string, error) { return "", nil }
func (f *fakeStore) VerifyEventIntegrity(context.Context) error       { return nil }

func (f *fakeStore) ListAuditRecords(context.Context, storage.AuditFilter) ([]*domain.AuditRecord, error) {
	return nil, nil
}
func (f *fakeStore) CreateAuditRecord(context.Context, *domain.AuditRecord) error { return nil }

func (f *fakeStore) CreateSecret(context.Context, *domain.Secret) error { return nil }
func (f *fakeStore) GetSecret(context.Context, string, string, string) (*domain.Secret, error) {
	return nil, errors.New("not found")
}
func (f *fakeStore) GetSecretMetadata(context.Context, string) (*domain.SecretMetadata, error) {
	return nil, errors.New("not found")
}
func (f *fakeStore) ListSecrets(context.Context, string) ([]*domain.SecretMetadata, error) {
	return nil, nil
}
func (f *fakeStore) RotateSecret(context.Context, string, []byte, []byte) error { return nil }
func (f *fakeStore) DeleteSecret(context.Context, string) error                 { return nil }

func (f *fakeStore) CreateProject(context.Context, *domain.Project) error { return nil }
func (f *fakeStore) GetProject(context.Context, string) (*domain.Project, error) {
	return nil, errors.New("not found")
}
func (f *fakeStore) ListProjects(context.Context, storage.ProjectFilter) ([]*domain.Project, error) {
	return nil, nil
}
func (f *fakeStore) GetProjectChain(context.Context, string) ([]*domain.Project, error) {
	return nil, nil
}
func (f *fakeStore) UpdateProject(context.Context, *domain.Project) error { return nil }
func (f *fakeStore) DeleteProject(context.Context, string) error          { return nil }

func (f *fakeStore) CreateResource(context.Context, *domain.ProjectResource) error { return nil }
func (f *fakeStore) GetResource(context.Context, string) (*domain.ProjectResource, error) {
	return nil, errors.New("not found")
}
func (f *fakeStore) ListResources(context.Context, storage.ResourceFilter) ([]*domain.ProjectResource, error) {
	return nil, nil
}
func (f *fakeStore) FindResourceByURI(context.Context, domain.ResourceType, string) (*domain.ProjectResource, error) {
	return nil, errors.New("not found")
}
func (f *fakeStore) DeleteResource(context.Context, string) error { return nil }

func (f *fakeStore) SetProjectID(context.Context, string) error { return nil }

func (f *fakeStore) CreateConfigSource(context.Context, *domain.ConfigSource) error { return nil }
func (f *fakeStore) GetConfigSource(context.Context, string) (*domain.ConfigSource, error) {
	return nil, errors.New("not found")
}
func (f *fakeStore) ListConfigSources(context.Context, string) ([]*domain.ConfigSource, error) {
	return nil, nil
}
func (f *fakeStore) CreateConfigSnapshot(context.Context, *domain.EffectiveConfigSnapshot) error {
	return nil
}
func (f *fakeStore) GetConfigSnapshot(context.Context, string) (*domain.EffectiveConfigSnapshot, error) {
	return nil, errors.New("not found")
}
func (f *fakeStore) ListConfigSnapshots(context.Context, string) ([]*domain.EffectiveConfigSnapshot, error) {
	return nil, nil
}

func (f *fakeStore) CreateSessionInvocation(context.Context, *domain.SessionInvocation) error {
	return nil
}
func (f *fakeStore) GetSessionInvocation(context.Context, string) (*domain.SessionInvocation, error) {
	return nil, errors.New("not found")
}
func (f *fakeStore) ListSessionInvocations(context.Context, string) ([]*domain.SessionInvocation, error) {
	return nil, nil
}

func (f *fakeStore) CreateSessionResult(context.Context, *domain.SessionResult) error { return nil }
func (f *fakeStore) GetSessionResult(context.Context, string) (*domain.SessionResult, error) {
	return nil, errors.New("not found")
}
func (f *fakeStore) ListSessionResults(context.Context, string) ([]*domain.SessionResult, error) {
	return nil, nil
}

func (f *fakeStore) CreateStreamRecord(context.Context, *domain.StreamRecord) error { return nil }
func (f *fakeStore) ListStreamRecords(context.Context, string, int, int) ([]*domain.StreamRecord, error) {
	return nil, nil
}

func (f *fakeStore) Migrate(context.Context) error { return nil }
func (f *fakeStore) Close() error                  { return nil }

func strPtr(s string) *string { return &s }

// newTestServer wires up an in-memory store, token issuer, result manager,
// transition service, and HTTP test server with the given policy.
func newTestServer(t *testing.T, policy Policy) (*httptest.Server, *TokenIssuer, *fakeStore, *SessionToken) {
	t.Helper()
	store := newFakeStore()
	// Pre-seed the task the agent session is bound to.
	store.tasks["task-1"] = &domain.Task{
		ID:     "task-1",
		Title:  "seeded",
		Status: domain.TaskStatusRunning,
	}
	issuer := NewTokenIssuer([]byte("test-signing-key-32-bytes-long!"))
	resultMgr := NewResultFileManager(t.TempDir(), []byte("result-signing-key-32b!!"))
	trans := transv2.NewTransitionService(store)
	srv := NewServer("127.0.0.1:0", issuer, resultMgr, trans)
	srv.SetPolicy(policy)

	st, err := issuer.Issue("sess-1", "task-1", "proj-1", "runner-1", "profile-1",
		[]string{ScopeResultWrite, ScopeArtifactWrite, ScopeCommentWrite, ScopeTaskPropose, ScopeSessionSpawn},
		time.Hour)
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts, issuer, store, st
}

func doRequest(t *testing.T, ts *httptest.Server, token, path string, body any) *http.Response {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequest(http.MethodPost, ts.URL+path, r)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	return resp
}

func bodyString(t *testing.T, resp *http.Response) string {
	t.Helper()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	resp.Body.Close()
	return string(b)
}

// TestForgedDoneRejected: an agent attempts to set its task to "done" via the
// result endpoint. Even with task_status_update=allow the transition service
// forbids agents from applying "done", so the request must be rejected and the
// task must remain non-done.
func TestForgedDoneRejected(t *testing.T) {
	ts, _, store, st := newTestServer(t, Policy{TaskStatusUpdate: PolicyAllow})

	resp := doRequest(t, ts, st.Token, "/v1/agent/session/result", ResultRequest{
		ResultFile: ResultFile{Status: "success"},
		TaskStatus: "done",
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for forged done, got %d: %s", resp.StatusCode, bodyString(t, resp))
	}

	task, err := store.GetTask(context.Background(), "task-1")
	if err != nil {
		t.Fatalf("get task: %v", err)
	}
	if task.Status == domain.TaskStatusDone {
		t.Fatalf("task must NOT be done, got %s", task.Status)
	}
}

// TestForgedDoneProposedNotApplied: with task_status_update=propose the agent's
// request to set done is recorded as a proposal only, never applied.
func TestForgedDoneProposedNotApplied(t *testing.T) {
	ts, _, store, st := newTestServer(t, Policy{TaskStatusUpdate: PolicyPropose})

	resp := doRequest(t, ts, st.Token, "/v1/agent/session/result", ResultRequest{
		ResultFile: ResultFile{Status: "success"},
		TaskStatus: "done",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 (proposal recorded), got %d: %s", resp.StatusCode, bodyString(t, resp))
	}

	task, err := store.GetTask(context.Background(), "task-1")
	if err != nil {
		t.Fatalf("get task: %v", err)
	}
	if task.Status == domain.TaskStatusDone {
		t.Fatalf("task must NOT be done under propose policy, got %s", task.Status)
	}
}

// TestForgedApprovalRejected: an agent attempts to approve an approval gate
// via the result endpoint. Agents must never be able to decide approvals.
func TestForgedApprovalRejected(t *testing.T) {
	ts, _, store, st := newTestServer(t, Policy{})

	// Seed a pending approval the agent will try to approve.
	appr := &domain.Approval{
		ID:        "appr-1",
		Status:    domain.ApprovalStatusPending,
		TaskID:    strPtr("task-1"),
		SessionID: strPtr("sess-1"),
	}
	store.approvals["appr-1"] = appr

	resp := doRequest(t, ts, st.Token, "/v1/agent/session/result", ResultRequest{
		ResultFile:       ResultFile{Status: "success"},
		ApprovalDecision: &ApprovalDecision{ApprovalID: "appr-1", Decision: "approved", Comment: "lgtm"},
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for agent approval, got %d: %s", resp.StatusCode, bodyString(t, resp))
	}

	got, err := store.GetApproval(context.Background(), "appr-1")
	if err != nil {
		t.Fatalf("get approval: %v", err)
	}
	if got.Status != domain.ApprovalStatusPending {
		t.Fatalf("approval must remain pending, got %s", got.Status)
	}
}

// TestPrivilegedTaskCreationRejected: an agent whose child_task_create policy
// is "deny" attempts to create a child task and must be rejected.
func TestPrivilegedTaskCreationRejected(t *testing.T) {
	ts, _, store, st := newTestServer(t, Policy{ChildTaskCreate: PolicyDeny})

	resp := doRequest(t, ts, st.Token, "/v1/agent/tasks/propose", TaskProposeRequest{
		Title: "child task",
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for denied child task creation, got %d: %s", resp.StatusCode, bodyString(t, resp))
	}

	if len(store.tasks) != 1 {
		t.Fatalf("no new task should have been created, store has %d tasks", len(store.tasks))
	}
}

// TestTaskCreationDraftAndAllow: with "draft" the task is created as backlog,
// and with "allow" it is created as ready.
func TestTaskCreationDraftAndAllow(t *testing.T) {
	t.Run("draft", func(t *testing.T) {
		ts, _, store, st := newTestServer(t, Policy{ChildTaskCreate: PolicyDraft})
		resp := doRequest(t, ts, st.Token, "/v1/agent/tasks/propose", TaskProposeRequest{Title: "draft child"})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("expected 201, got %d: %s", resp.StatusCode, bodyString(t, resp))
		}
		var found bool
		for _, task := range store.tasks {
			if task.Title == "draft child" {
				found = true
				if task.Status != domain.TaskStatusBacklog {
					t.Errorf("draft task status = %s, want backlog", task.Status)
				}
			}
		}
		if !found {
			t.Fatal("draft child task was not created")
		}
	})

	t.Run("allow", func(t *testing.T) {
		ts, _, store, st := newTestServer(t, Policy{ChildTaskCreate: PolicyAllow})
		resp := doRequest(t, ts, st.Token, "/v1/agent/tasks/propose", TaskProposeRequest{Title: "allowed child"})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("expected 201, got %d: %s", resp.StatusCode, bodyString(t, resp))
		}
		for _, task := range store.tasks {
			if task.Title == "allowed child" && task.Status != domain.TaskStatusReady {
				t.Errorf("allowed task status = %s, want ready", task.Status)
			}
		}
	})
}

// TestTokenLeakPrevention: the raw token value must never appear in any
// response body or error message, regardless of failure mode.
func TestTokenLeakPrevention(t *testing.T) {
	ts, _, _, st := newTestServer(t, Policy{})

	cases := []struct {
		name  string
		token string
		path  string
		body  any
	}{
		{"valid token wrong scope path", st.Token, "/v1/agent/comments", CommentRequest{Body: "hi"}},
		{"garbage token", "not-a-real-token", "/v1/agent/comments", CommentRequest{Body: "hi"}},
		{"empty token", "", "/v1/agent/comments", CommentRequest{Body: "hi"}},
		{"malformed auth", st.Token, "/v1/agent/session/result", ResultRequest{ResultFile: ResultFile{}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := doRequest(t, ts, tc.token, tc.path, tc.body)
			bs := bodyString(t, resp)
			if strings.Contains(bs, st.Token) {
				t.Fatalf("token leaked in response body for %q: %s", tc.name, bs)
			}
		})
	}

	// Also confirm a bare token in the Authorization header with no Bearer
	// prefix is rejected without echoing the token.
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/agent/comments", bytes.NewReader([]byte(`{"body":"x"}`)))
	req.Header.Set("Authorization", st.Token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	bs := bodyString(t, resp)
	if strings.Contains(bs, st.Token) {
		t.Fatalf("token leaked in no-prefix response: %s", bs)
	}
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("expected 401 for malformed auth header, got %d", resp.StatusCode)
	}
}

// TestArtifactPathEscape: an agent attempts to upload an artifact whose path
// escapes the worktree sandbox; the request must be rejected.
func TestArtifactPathEscape(t *testing.T) {
	ts, _, _, st := newTestServer(t, Policy{})

	resp := doRequest(t, ts, st.Token, "/v1/agent/artifacts", ArtifactUploadRequest{
		Path: "../../../etc/passwd",
		Type: "file",
		Name: "passwd",
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for path escape, got %d: %s", resp.StatusCode, bodyString(t, resp))
	}
	if !strings.Contains(bodyString(t, resp), "escape") && !strings.Contains(bodyString(t, resp), "sandbox") {
		t.Errorf("expected escape-related error, got: %s", bodyString(t, resp))
	}
}

// TestArtifactUploadDeniedByPolicy: artifact_upload=deny rejects uploads.
func TestArtifactUploadDeniedByPolicy(t *testing.T) {
	ts, _, _, st := newTestServer(t, Policy{ArtifactUpload: PolicyDeny})

	resp := doRequest(t, ts, st.Token, "/v1/agent/artifacts", ArtifactUploadRequest{
		Path: "out/report.txt",
		Type: "file",
		Name: "report",
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for denied artifact upload, got %d: %s", resp.StatusCode, bodyString(t, resp))
	}
}

// TestExpiredTokenRejected: an expired token is rejected by every endpoint.
func TestExpiredTokenRejected(t *testing.T) {
	ts, issuer, _, _ := newTestServer(t, Policy{})

	expired, err := issuer.Issue("sess-2", "task-2", "proj-1", "runner-1", "profile-1",
		[]string{ScopeResultWrite, ScopeArtifactWrite, ScopeCommentWrite, ScopeTaskPropose, ScopeSessionSpawn},
		1*time.Millisecond)
	if err != nil {
		t.Fatalf("issue expired token: %v", err)
	}
	time.Sleep(10 * time.Millisecond)

	for _, tc := range []struct {
		name string
		path string
		body any
	}{
		{"result", "/v1/agent/session/result", ResultRequest{ResultFile: ResultFile{Status: "success"}}},
		{"artifacts", "/v1/agent/artifacts", ArtifactUploadRequest{Path: "out.txt", Type: "file", Name: "out"}},
		{"comments", "/v1/agent/comments", CommentRequest{Body: "hi"}},
		{"tasks/propose", "/v1/agent/tasks/propose", TaskProposeRequest{Title: "x"}},
		{"sessions/spawn", "/v1/agent/sessions/spawn", SpawnRequest{TaskID: "task-1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := doRequest(t, ts, expired.Token, tc.path, tc.body)
			if resp.StatusCode != http.StatusUnauthorized {
				t.Fatalf("expected 401 for expired token on %s, got %d: %s", tc.name, resp.StatusCode, bodyString(t, resp))
			}
		})
	}
}

// TestSessionSpawnApprovalRequired: with child_session_spawn=approval_required
// the child session is created and a pending approval is recorded.
func TestSessionSpawnApprovalRequired(t *testing.T) {
	ts, _, store, st := newTestServer(t, Policy{ChildSessionSpawn: PolicyApprovalRequired})

	resp := doRequest(t, ts, st.Token, "/v1/agent/sessions/spawn", SpawnRequest{
		TaskID:          "task-1",
		AgentProfileRef: "profile-1",
		RunnerRef:       "runner-1",
		Mode:            "autonomous",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", resp.StatusCode, bodyString(t, resp))
	}

	var created int
	for range store.sessions {
		created++
	}
	// one seeded is not added; sessions store only contains spawned ones
	if created == 0 {
		t.Fatal("child session was not created")
	}
	if len(store.approvals) == 0 {
		t.Fatal("approval gate was not created for approval_required spawn")
	}
	for _, a := range store.approvals {
		if a.Status != domain.ApprovalStatusPending {
			t.Errorf("spawn approval status = %s, want pending", a.Status)
		}
	}
}

// TestSessionSpawnDenied: child_session_spawn=deny rejects spawn requests.
func TestSessionSpawnDenied(t *testing.T) {
	ts, _, store, st := newTestServer(t, Policy{ChildSessionSpawn: PolicyDeny})

	resp := doRequest(t, ts, st.Token, "/v1/agent/sessions/spawn", SpawnRequest{
		TaskID:          "task-1",
		AgentProfileRef: "profile-1",
		RunnerRef:       "runner-1",
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for denied spawn, got %d: %s", resp.StatusCode, bodyString(t, resp))
	}
	if len(store.sessions) != 0 {
		t.Fatalf("no session should be created, got %d", len(store.sessions))
	}
}

// TestCommentEndpointHappyPath: a valid comment is accepted and recorded.
func TestCommentEndpointHappyPath(t *testing.T) {
	ts, _, store, st := newTestServer(t, Policy{})

	resp := doRequest(t, ts, st.Token, "/v1/agent/comments", CommentRequest{Body: "looks good"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", resp.StatusCode, bodyString(t, resp))
	}

	var foundRequested bool
	for _, e := range store.events {
		if e.Type == domain.EventAgentRequested && strings.Contains(e.Payload, "comment.add") {
			foundRequested = true
		}
	}
	if !foundRequested {
		t.Error("expected an agent.action.requested event for the comment")
	}
}

// TestMissingScopeRejected: a token lacking the required scope is rejected.
func TestMissingScopeRejected(t *testing.T) {
	ts, issuer, _, _ := newTestServer(t, Policy{})

	limited, err := issuer.Issue("sess-3", "task-1", "proj-1", "runner-1", "profile-1",
		[]string{ScopeCommentWrite}, time.Hour)
	if err != nil {
		t.Fatalf("issue limited token: %v", err)
	}

	resp := doRequest(t, ts, limited.Token, "/v1/agent/session/result", ResultRequest{
		ResultFile: ResultFile{Status: "success"},
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for missing scope, got %d: %s", resp.StatusCode, bodyString(t, resp))
	}
}

// TestResultSessionIDForgeryPrevented: the agent cannot override session_id /
// task_id in the result body; the server binds them to the token.
func TestResultSessionIDForgeryPrevented(t *testing.T) {
	ts, _, store, st := newTestServer(t, Policy{})

	resp := doRequest(t, ts, st.Token, "/v1/agent/session/result", ResultRequest{
		ResultFile: ResultFile{SessionID: "victim-session", TaskID: "victim-task", Status: "success"},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", resp.StatusCode, bodyString(t, resp))
	}

	read, err := store.GetTask(context.Background(), "task-1")
	if err != nil {
		t.Fatalf("get task: %v", err)
	}
	// victim-task must not have been touched
	if read.Status != domain.TaskStatusRunning {
		t.Errorf("victim task should be untouched, status = %s", read.Status)
	}
}
