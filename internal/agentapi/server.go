package agentapi

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/rzv/agents-orchestrator/internal/domain"
	transv2 "github.com/rzv/agents-orchestrator/internal/transition/v2"
)

// Scope constants carried by a SessionToken. Endpoints require the matching
// scope to be present in the token's Scopes field.
const (
	ScopeResultWrite   = "result:write"
	ScopeArtifactWrite = "artifact:write"
	ScopeCommentWrite  = "comment:write"
	ScopeTaskPropose   = "task:propose"
	ScopeSessionSpawn  = "session:spawn"
)

// Policy mirrors config.PolicyConfig and is enforced by every handler.
// Empty fields default to the safest permissive-but-safe behaviour:
//   - ChildTaskCreate:   "" -> "allow"
//   - ChildSessionSpawn: "" -> "allow"
//   - TaskStatusUpdate:  "" -> "propose" (agents propose by default)
//   - ArtifactUpload:    "" -> "allow"
const (
	PolicyDeny             = "deny"
	PolicyDraft            = "draft"
	PolicyAllow            = "allow"
	PolicyApprovalRequired = "approval_required"
	PolicyPropose          = "propose"
)

type Policy struct {
	ChildTaskCreate   string
	ChildSessionSpawn string
	TaskStatusUpdate  string
	ArtifactUpload    string
}

func (p Policy) childTaskCreate() string {
	if p.ChildTaskCreate == "" {
		return PolicyAllow
	}
	return p.ChildTaskCreate
}
func (p Policy) childSessionSpawn() string {
	if p.ChildSessionSpawn == "" {
		return PolicyAllow
	}
	return p.ChildSessionSpawn
}
func (p Policy) taskStatusUpdate() string {
	if p.TaskStatusUpdate == "" {
		return PolicyPropose
	}
	return p.TaskStatusUpdate
}
func (p Policy) artifactUpload() string {
	if p.ArtifactUpload == "" {
		return PolicyAllow
	}
	return p.ArtifactUpload
}

// Server exposes the scoped Agent API over net/http.
type Server struct {
	addr          string
	issuer        *TokenIssuer
	resultMgr     *ResultFileManager
	transitionSvc *transv2.TransitionService
	policy        Policy
	httpServer    *http.Server
	ln            net.Listener
}

// NewServer constructs a Server bound to addr. The Policy field may be set
// after construction to tighten or loosen enforcement per endpoint.
func NewServer(addr string, issuer *TokenIssuer, resultMgr *ResultFileManager, transitionSvc *transv2.TransitionService) *Server {
	s := &Server{
		addr:          addr,
		issuer:        issuer,
		resultMgr:     resultMgr,
		transitionSvc: transitionSvc,
	}
	return s
}

// SetPolicy overrides the enforcement policy. Not safe to call once the
// server is serving requests.
func (s *Server) SetPolicy(p Policy) { s.policy = p }

// Policy returns the current enforcement policy.
func (s *Server) Policy() Policy { return s.policy }

// Handler returns the configured http.Handler. Useful for testing with
// httptest.NewServer without binding to a real port.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/agent/session/result", s.handleSessionResult)
	mux.HandleFunc("POST /v1/agent/artifacts", s.handleArtifactUpload)
	mux.HandleFunc("POST /v1/agent/comments", s.handleComment)
	mux.HandleFunc("POST /v1/agent/tasks/propose", s.handleTaskPropose)
	mux.HandleFunc("POST /v1/agent/sessions/spawn", s.handleSessionSpawn)
	return mux
}

// ListenAndServe binds the configured address and serves the Agent API.
func (s *Server) ListenAndServe() error {
	s.httpServer = &http.Server{
		Addr:              s.addr,
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	ln, err := net.Listen("tcp", s.addr)
	if err != nil {
		return err
	}
	s.ln = ln
	return s.httpServer.Serve(ln)
}

// authenticate extracts the bearer token from the Authorization header,
// resolves it via the issuer registry, and validates signature/expiry/revocation.
// Errors are deliberately generic and never include the token value.
func (s *Server) authenticate(r *http.Request) (*SessionToken, error) {
	auth := r.Header.Get("Authorization")
	const prefix = "Bearer "
	if !strings.HasPrefix(auth, prefix) {
		return nil, fmt.Errorf("missing or invalid authorization header")
	}
	raw := strings.TrimSpace(strings.TrimPrefix(auth, prefix))
	if raw == "" {
		return nil, fmt.Errorf("missing bearer token")
	}
	st, ok := s.issuer.Lookup(raw)
	if !ok {
		return nil, fmt.Errorf("token not recognized")
	}
	valid, err := s.issuer.Validate(st)
	if err != nil {
		return nil, fmt.Errorf("token validation failed")
	}
	if !valid {
		return nil, fmt.Errorf("token validation failed")
	}
	return st, nil
}

func hasScope(st *SessionToken, scope string) bool {
	for _, sc := range st.Scopes {
		if sc == scope {
			return true
		}
	}
	return false
}

func respondJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if v == nil {
		return
	}
	_ = json.NewEncoder(w).Encode(v)
}

// respondError writes a JSON error envelope. The message must never contain
// the raw token, secrets, or other sensitive material.
func respondError(w http.ResponseWriter, code int, msg string) {
	respondJSON(w, code, map[string]string{"error": msg})
}

// actorFor returns the actor string recorded against the acting session.
func actorFor(st *SessionToken) string {
	if st == nil {
		return "agent"
	}
	return "agent:" + st.SessionID
}

type ResultRequest struct {
	ResultFile
	TaskStatus       string            `json:"task_status,omitempty"`
	ApprovalDecision *ApprovalDecision `json:"approval,omitempty"`
}

type ApprovalDecision struct {
	ApprovalID string `json:"approval_id"`
	Decision   string `json:"decision"`
	Comment    string `json:"comment,omitempty"`
}

type ResultResponse struct {
	OK          bool   `json:"ok"`
	ResultPath  string `json:"result_path,omitempty"`
	TaskStatus  string `json:"task_status,omitempty"`
	TaskApplied bool   `json:"task_applied,omitempty"`
	Approval    string `json:"approval,omitempty"`
}

func (s *Server) handleSessionResult(w http.ResponseWriter, r *http.Request) {
	st, err := s.authenticate(r)
	if err != nil {
		respondError(w, http.StatusUnauthorized, err.Error())
		return
	}
	if !hasScope(st, ScopeResultWrite) {
		respondError(w, http.StatusForbidden, "missing required scope: "+ScopeResultWrite)
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, maxResultSize+1))
	if err != nil {
		respondError(w, http.StatusBadRequest, "failed to read request body")
		return
	}
	if int64(len(body)) > maxResultSize {
		respondError(w, http.StatusRequestEntityTooLarge, "result exceeds max size")
		return
	}

	var req ResultRequest
	if err := json.Unmarshal(body, &req); err != nil {
		respondError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	// Bind the result to the authenticated session/task. The agent cannot
	// forge these fields; whatever it sends is overwritten.
	req.ResultFile.SessionID = st.SessionID
	req.ResultFile.TaskID = st.TaskID

	// Validate the ResultFile portion against the schema.
	fileBytes, err := json.Marshal(req.ResultFile)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to marshal result")
		return
	}
	if err := ValidateResultSchema(fileBytes, ""); err != nil {
		respondError(w, http.StatusBadRequest, err.Error())
		return
	}

	path, err := s.resultMgr.Write(st.SessionID, st.TaskID, st.ProjectID, &req.ResultFile)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to persist result")
		return
	}

	resp := ResultResponse{OK: true, ResultPath: path}
	ctx := r.Context()

	// Optional task status transition proposed alongside the result.
	if req.TaskStatus != "" {
		switch s.policy.taskStatusUpdate() {
		case PolicyDeny:
			_ = s.transitionSvc.RecordAgentRejection(ctx, st.SessionID, "task.transition", "policy denies task_status_update")
			respondError(w, http.StatusForbidden, "task status updates are denied by policy")
			return
		case PolicyPropose:
			_ = s.transitionSvc.RecordAgentRequest(ctx, st.SessionID, "task.transition.proposed", `{"target":"`+req.TaskStatus+`"}`)
			resp.TaskStatus = req.TaskStatus
			resp.TaskApplied = false
		case PolicyAllow:
			if err := s.transitionSvc.TransitionTask(ctx, st.TaskID, actorFor(st), domain.TaskStatus(req.TaskStatus)); err != nil {
				_ = s.transitionSvc.RecordAgentRejection(ctx, st.SessionID, "task.transition", err.Error())
				respondError(w, http.StatusForbidden, "task transition not permitted: "+err.Error())
				return
			}
			resp.TaskStatus = req.TaskStatus
			resp.TaskApplied = true
		default:
			respondError(w, http.StatusForbidden, "unknown task_status_update policy")
			return
		}
	}

	// Optional approval decision. Agents may never decide an approval gate;
	// the transition service enforces this, and we surface it as 403.
	if req.ApprovalDecision != nil && req.ApprovalDecision.ApprovalID != "" {
		decision := domain.ApprovalStatus(req.ApprovalDecision.Decision)
		if err := s.transitionSvc.DecideApproval(ctx, req.ApprovalDecision.ApprovalID, actorFor(st), decision, req.ApprovalDecision.Comment); err != nil {
			_ = s.transitionSvc.RecordAgentRejection(ctx, st.SessionID, "approval.decide", "agents cannot decide approvals")
			respondError(w, http.StatusForbidden, "agents are not permitted to decide approvals")
			return
		}
		resp.Approval = "decided"
	}

	_ = s.transitionSvc.RecordAgentRequest(ctx, st.SessionID, "session.result", `{"status":"`+req.ResultFile.Status+`"}`)
	respondJSON(w, http.StatusOK, resp)
}

type ArtifactUploadRequest struct {
	Path string `json:"path"`
	Type string `json:"type"`
	Name string `json:"name"`
}

func (s *Server) handleArtifactUpload(w http.ResponseWriter, r *http.Request) {
	st, err := s.authenticate(r)
	if err != nil {
		respondError(w, http.StatusUnauthorized, err.Error())
		return
	}
	if !hasScope(st, ScopeArtifactWrite) {
		respondError(w, http.StatusForbidden, "missing required scope: "+ScopeArtifactWrite)
		return
	}
	if s.policy.artifactUpload() == PolicyDeny {
		_ = s.transitionSvc.RecordAgentRejection(r.Context(), st.SessionID, "artifact.upload", "policy denies artifact_upload")
		respondError(w, http.StatusForbidden, "artifact uploads are denied by policy")
		return
	}

	var req ArtifactUploadRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, maxResultSize)).Decode(&req); err != nil {
		respondError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if err := validateArtifactPath(req.Path, ""); err != nil {
		_ = s.transitionSvc.RecordAgentRejection(r.Context(), st.SessionID, "artifact.upload", err.Error())
		respondError(w, http.StatusBadRequest, err.Error())
		return
	}
	_ = s.transitionSvc.RecordAgentRequest(r.Context(), st.SessionID, "artifact.upload", `{"path":"`+req.Path+`","type":"`+req.Type+`"}`)
	respondJSON(w, http.StatusOK, map[string]any{"ok": true, "path": req.Path})
}

type CommentRequest struct {
	Body string `json:"body"`
}

func (s *Server) handleComment(w http.ResponseWriter, r *http.Request) {
	st, err := s.authenticate(r)
	if err != nil {
		respondError(w, http.StatusUnauthorized, err.Error())
		return
	}
	if !hasScope(st, ScopeCommentWrite) {
		respondError(w, http.StatusForbidden, "missing required scope: "+ScopeCommentWrite)
		return
	}
	var req CommentRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, maxResultSize)).Decode(&req); err != nil {
		respondError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if strings.TrimSpace(req.Body) == "" {
		respondError(w, http.StatusBadRequest, "comment body is empty")
		return
	}
	_ = s.transitionSvc.RecordAgentRequest(r.Context(), st.SessionID, "comment.add", fmt.Sprintf(`{"body":%q}`, req.Body))
	respondJSON(w, http.StatusOK, map[string]any{"ok": true})
}

type TaskProposeRequest struct {
	Title        string `json:"title"`
	Description  string `json:"description,omitempty"`
	ParentTaskID string `json:"parent_task_id,omitempty"`
}

func (s *Server) handleTaskPropose(w http.ResponseWriter, r *http.Request) {
	st, err := s.authenticate(r)
	if err != nil {
		respondError(w, http.StatusUnauthorized, err.Error())
		return
	}
	if !hasScope(st, ScopeTaskPropose) {
		respondError(w, http.StatusForbidden, "missing required scope: "+ScopeTaskPropose)
		return
	}
	switch s.policy.childTaskCreate() {
	case PolicyDeny:
		_ = s.transitionSvc.RecordAgentRejection(r.Context(), st.SessionID, "task.propose", "policy denies child_task_create")
		respondError(w, http.StatusForbidden, "child task creation is denied by policy")
		return
	case PolicyDraft, PolicyAllow:
	default:
		respondError(w, http.StatusForbidden, "unknown child_task_create policy")
		return
	}

	var req TaskProposeRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, maxResultSize)).Decode(&req); err != nil {
		respondError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if strings.TrimSpace(req.Title) == "" {
		respondError(w, http.StatusBadRequest, "task title is required")
		return
	}
	parent := req.ParentTaskID
	if parent == "" {
		parent = st.TaskID
	}
	asDraft := s.policy.childTaskCreate() == PolicyDraft
	task, err := s.transitionSvc.ProposeChildTask(r.Context(), st.SessionID, parent, st.ProjectID, req.Title, req.Description, asDraft)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to create child task")
		return
	}
	respondJSON(w, http.StatusCreated, task)
}

type SpawnRequest struct {
	TaskID          string `json:"task_id"`
	AgentProfileRef string `json:"agent_profile_ref"`
	RunnerRef       string `json:"runner_ref"`
	Mode            string `json:"mode,omitempty"`
}

func (s *Server) handleSessionSpawn(w http.ResponseWriter, r *http.Request) {
	st, err := s.authenticate(r)
	if err != nil {
		respondError(w, http.StatusUnauthorized, err.Error())
		return
	}
	if !hasScope(st, ScopeSessionSpawn) {
		respondError(w, http.StatusForbidden, "missing required scope: "+ScopeSessionSpawn)
		return
	}
	switch s.policy.childSessionSpawn() {
	case PolicyDeny, PolicyApprovalRequired, PolicyAllow:
	default:
		respondError(w, http.StatusForbidden, "unknown child_session_spawn policy")
		return
	}
	if s.policy.childSessionSpawn() == PolicyDeny {
		_ = s.transitionSvc.RecordAgentRejection(r.Context(), st.SessionID, "session.spawn", "policy denies child_session_spawn")
		respondError(w, http.StatusForbidden, "child session spawn is denied by policy")
		return
	}

	var req SpawnRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, maxResultSize)).Decode(&req); err != nil {
		respondError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	taskID := req.TaskID
	if taskID == "" {
		taskID = st.TaskID
	}
	pendingApproval := s.policy.childSessionSpawn() == PolicyApprovalRequired
	sess, err := s.transitionSvc.SpawnChildSession(r.Context(), st.SessionID, taskID, st.ProjectID, req.AgentProfileRef, req.RunnerRef, req.Mode, pendingApproval)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to spawn child session")
		return
	}
	respondJSON(w, http.StatusCreated, sess)
}
