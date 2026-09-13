package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/rzv/agents-orchestrator/internal/application"
	"github.com/rzv/agents-orchestrator/internal/config/v1"
	"github.com/rzv/agents-orchestrator/internal/domain"
)

// --- DTO types ---

type errorResponse struct {
	Error string `json:"error"`
	Code  string `json:"code,omitempty"`
}

type projectRequest struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Actor       string `json:"actor,omitempty"`
	Resource    string `json:"resource"`
}

type projectResponse struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	CreatedBy   string `json:"created_by"`
	CreatedAt   string `json:"created_at"`
	Version     int    `json:"version"`
	ResourceURI string `json:"resource_uri"`
}

type taskRequest struct {
	ProjectID   string `json:"project_id"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Actor       string `json:"actor,omitempty"`
}

type taskResponse struct {
	ID          string `json:"id"`
	ProjectID   string `json:"project_id"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Status      string `json:"status"`
	CreatedBy   string `json:"created_by"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
	Version     int    `json:"version"`
}

type transitionRequest struct {
	To     string `json:"to"`
	Actor  string `json:"actor,omitempty"`
	Reason string `json:"reason,omitempty"`
}

type startSessionRequest struct {
	TaskID        string             `json:"task_id"`
	Actor         string             `json:"actor,omitempty"`
	Argv          []string           `json:"argv"`
	BaseRef       string             `json:"base_ref,omitempty"`
	Branch        string             `json:"branch,omitempty"`
	Secrets       []secretBindingDTO `json:"secrets,omitempty"`
	Artifacts     []string           `json:"artifacts,omitempty"`
	ExecutionMode string             `json:"execution_mode,omitempty"`
	RunnerType    string             `json:"runner_type,omitempty"`
	Profile       string             `json:"profile,omitempty"`
	ResourceRef   string             `json:"resource_ref,omitempty"`
}

type runRequest struct {
	WorkingDir string             `json:"working_dir"`
	Request    string             `json:"request,omitempty"`
	ProjectID  string             `json:"project_id,omitempty"`
	TaskID     string             `json:"task_id,omitempty"`
	Profile    string             `json:"profile,omitempty"`
	Mode       string             `json:"mode,omitempty"`
	Actor      string             `json:"actor,omitempty"`
	Secrets    []secretBindingDTO `json:"secrets,omitempty"`
	Artifacts  []string           `json:"artifacts,omitempty"`
}

type secretBindingDTO struct {
	Name     string `json:"name"`
	SecretID string `json:"secret_id"`
	Scope    string `json:"scope"`
}

type sessionResponse struct {
	ID            string            `json:"id"`
	TaskID        string            `json:"task_id"`
	ProjectID     string            `json:"project_id"`
	RunnerType    string            `json:"runner_type"`
	Status        string            `json:"status"`
	CreatedBy     string            `json:"created_by"`
	CreatedAt     string            `json:"created_at"`
	UpdatedAt     string            `json:"updated_at"`
	Version       int               `json:"version"`
	SnapshotID    string            `json:"snapshot_id,omitempty"`
	ExecutionMode string            `json:"execution_mode,omitempty"`
	ToolMetadata  map[string]string `json:"tool_metadata,omitempty"`
}

type runResponse struct {
	sessionResponse
	DiscoveryKind string `json:"discovery_kind"`
	WorkspaceKind string `json:"workspace_kind"`
	ResourceType  string `json:"resource_type"`
}

type retrySessionRequest struct {
	Actor string `json:"actor,omitempty"`
}

type cancelSessionRequest struct {
	Actor  string `json:"actor,omitempty"`
	Reason string `json:"reason,omitempty"`
}

type approvalResponse struct {
	ID        string  `json:"id"`
	TaskID    *string `json:"task_id,omitempty"`
	SessionID *string `json:"session_id,omitempty"`
	Status    string  `json:"status"`
	Actor     string  `json:"actor"`
	Comment   string  `json:"comment,omitempty"`
	CreatedAt string  `json:"created_at"`
}

type decideApprovalRequest struct {
	Decision string `json:"decision"`
	Actor    string `json:"actor,omitempty"`
	Comment  string `json:"comment,omitempty"`
}

type artifactResponse struct {
	ID        string `json:"id"`
	SessionID string `json:"session_id"`
	Name      string `json:"name"`
	SizeBytes int64  `json:"size_bytes"`
	SHA256    string `json:"sha256"`
	Preview   string `json:"preview,omitempty"`
	CreatedAt string `json:"created_at"`
}

type auditEventResponse struct {
	ID        string  `json:"id"`
	ProjectID string  `json:"project_id"`
	TaskID    *string `json:"task_id,omitempty"`
	SessionID *string `json:"session_id,omitempty"`
	Actor     string  `json:"actor"`
	Action    string  `json:"action"`
	Detail    string  `json:"detail"`
	Sequence  int64   `json:"sequence"`
	CreatedAt string  `json:"created_at"`
}

const timeRFC = time.RFC3339

// --- Helpers ---

func writeJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, errorResponse{Error: msg})
}

func decodeJSON(r *http.Request, v interface{}) error {
	body := http.MaxBytesReader(nil, r.Body, 1<<20) // 1 MiB limit
	defer body.Close()
	dec := json.NewDecoder(body)
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

func defaultActor(actor string) string {
	if actor == "" {
		return "local:http"
	}
	return actor
}

func idValue(p *domain.ID) *string {
	if p == nil {
		return nil
	}
	v := string(*p)
	return &v
}

func toSessionResponse(s domain.Session) sessionResponse {
	return sessionResponse{
		ID: string(s.ID), TaskID: string(s.TaskID), ProjectID: string(s.ProjectID),
		RunnerType: string(s.RunnerType), Status: string(s.Status), CreatedBy: s.CreatedBy,
		CreatedAt: s.CreatedAt.Format(timeRFC), UpdatedAt: s.UpdatedAt.Format(timeRFC), Version: s.Version,
	}
}

func toStartedSessionResponse(result application.StartSessionResult) sessionResponse {
	response := toSessionResponse(result.Session)
	response.SnapshotID = string(result.Snapshot.ID)
	response.ExecutionMode = string(result.Snapshot.ExecutionMode)
	response.ToolMetadata = result.Snapshot.ToolMetadata
	return response
}

func toRunResponse(result application.FastRunResult, started application.StartSessionResult) runResponse {
	return runResponse{
		sessionResponse: toStartedSessionResponse(started),
		DiscoveryKind:   result.DiscoveryKind,
		WorkspaceKind:   result.WorkspaceKind,
		ResourceType:    string(result.Resource.Type),
	}
}

func normalizeAPIMode(raw string) string {
	switch strings.TrimSpace(raw) {
	case "":
		return ""
	case "current":
		return string(domain.ExecutionModeCurrent)
	case "isolated":
		return string(domain.ExecutionModeIsolated)
	default:
		return raw
	}
}

func profileStartInput(cfg v1.Config, profileName string, requestedMode string, request string) (string, v1.RunProfile, string, []string, map[string]string, error) {
	selection, err := application.ResolveRunProfile(cfg, profileName)
	if err != nil {
		return "", v1.RunProfile{}, "", nil, nil, err
	}
	profile := selection.Profile
	if profile.AgentType != "" {
		return "", v1.RunProfile{}, "", nil, nil, fmt.Errorf("run API does not support agentapi profiles")
	}
	mode := normalizeAPIMode(requestedMode)
	if mode == "" {
		mode = normalizeAPIMode(profile.Mode)
	}
	argv := append([]string(nil), profile.Command...)
	if strings.TrimSpace(request) != "" {
		argv = append(argv, request)
	}
	return selection.Name, profile, mode, argv, application.RunProfileToolMetadataForRunner(selection.Name, profile, selection.RunnerType), nil
}

func (s *Server) handleRun(w http.ResponseWriter, r *http.Request) {
	if s.p1 == nil || s.p1.Run == nil || s.p1.StartSession == nil {
		writeError(w, http.StatusServiceUnavailable, "run unavailable")
		return
	}
	var req runRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if strings.TrimSpace(req.WorkingDir) == "" || !filepath.IsAbs(req.WorkingDir) || filepath.Clean(req.WorkingDir) != req.WorkingDir {
		writeError(w, http.StatusBadRequest, "working_dir must be an absolute canonical daemon-visible directory")
		return
	}
	profileName, profile, mode, argv, metadata, err := profileStartInput(s.p1.Config, req.Profile, req.Mode, req.Request)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, genericErr(err))
		return
	}
	bindings := make([]application.SecretBinding, len(req.Secrets))
	for i, binding := range req.Secrets {
		bindings[i] = application.SecretBinding{Name: binding.Name, Ref: domain.SecretRef{ID: binding.SecretID, Scope: binding.Scope}}
	}
	resolved, err := s.p1.Run.Resolve(r.Context(), application.FastRunInput{
		WorkingDir: req.WorkingDir, Request: req.Request, ProjectID: domain.ID(req.ProjectID), TaskID: domain.ID(req.TaskID),
		Profile: profileName, ProfileProvider: profile.Provider, ProfileModel: profile.Model, Mode: mode,
		ModeExplicit: strings.TrimSpace(req.Mode) != "" || strings.TrimSpace(profile.Mode) != "", Actor: defaultActor(req.Actor),
	})
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, genericErr(err))
		return
	}
	started, err := s.p1.StartSession.Execute(r.Context(), application.StartSessionInput{
		TaskID: resolved.Task.ID, Actor: defaultActor(req.Actor), Argv: argv, Secrets: bindings, Artifacts: req.Artifacts,
		ExecutionMode: resolved.Mode, RunnerType: string(profileRunnerType(s.p1.Config, profile)), Profile: profileName,
		ResourceRef: resolved.ResourceRef, ToolMetadata: metadata,
	})
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, genericErr(err))
		return
	}
	writeJSON(w, http.StatusCreated, toRunResponse(resolved, started))
}

func profileRunnerType(cfg v1.Config, profile v1.RunProfile) domain.RunnerType {
	typ := profile.Runner
	if typ == "" {
		typ = cfg.Runner.Type
	}
	return domain.RunnerType(typ)
}

// --- Handlers ---

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleReadiness(w http.ResponseWriter, r *http.Request) {
	if s.p1 == nil || s.p1.Store == nil {
		writeError(w, http.StatusServiceUnavailable, "not ready")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}

func (s *Server) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	var req projectRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	res, err := s.p1.RegisterProject.Execute(r.Context(), application.RegisterProjectInput{
		Name: req.Name, Description: req.Description, CreatedBy: defaultActor(req.Actor),
		Resource: application.ResourceInput{Type: domain.ResourceTypeGitRepo, Name: req.Name, URI: req.Resource},
	})
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, genericErr(err))
		return
	}
	writeJSON(w, http.StatusCreated, projectResponse{
		ID: string(res.Project.ID), Name: res.Project.Name, Description: res.Project.Description,
		CreatedBy: res.Project.CreatedBy, CreatedAt: res.Project.CreatedAt.Format(timeRFC),
		Version: res.Project.Version, ResourceURI: res.Resource.URI,
	})
}

func (s *Server) handleCreateTask(w http.ResponseWriter, r *http.Request) {
	var req taskRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	task, err := s.p1.CreateTask.Execute(r.Context(), application.CreateTaskInput{
		ProjectID: domain.ID(req.ProjectID), Title: req.Title, Description: req.Description, CreatedBy: defaultActor(req.Actor),
	})
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, genericErr(err))
		return
	}
	writeJSON(w, http.StatusCreated, taskResponse{
		ID: string(task.ID), ProjectID: string(task.ProjectID), Title: task.Title,
		Description: task.Description, Status: string(task.Status), CreatedBy: task.CreatedBy,
		CreatedAt: task.CreatedAt.Format(timeRFC), UpdatedAt: task.UpdatedAt.Format(timeRFC), Version: task.Version,
	})
}

func (s *Server) handleGetTask(w http.ResponseWriter, r *http.Request) {
	task, err := s.p1.GetTask.Execute(r.Context(), domain.ID(r.PathValue("id")))
	if err != nil {
		writeError(w, http.StatusNotFound, "task not found")
		return
	}
	writeJSON(w, http.StatusOK, taskResponse{
		ID: string(task.ID), ProjectID: string(task.ProjectID), Title: task.Title,
		Description: task.Description, Status: string(task.Status), CreatedBy: task.CreatedBy,
		CreatedAt: task.CreatedAt.Format(timeRFC), UpdatedAt: task.UpdatedAt.Format(timeRFC), Version: task.Version,
	})
}

func (s *Server) handleTransitionTask(w http.ResponseWriter, r *http.Request) {
	var req transitionRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	task, err := s.p1.TransitionTask.Execute(r.Context(), application.TransitionTaskInput{
		TaskID: domain.ID(r.PathValue("id")), To: domain.TaskStatus(req.To), Actor: defaultActor(req.Actor),
	})
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, genericErr(err))
		return
	}
	writeJSON(w, http.StatusOK, taskResponse{
		ID: string(task.ID), ProjectID: string(task.ProjectID), Title: task.Title,
		Description: task.Description, Status: string(task.Status), CreatedBy: task.CreatedBy,
		CreatedAt: task.CreatedAt.Format(timeRFC), UpdatedAt: task.UpdatedAt.Format(timeRFC), Version: task.Version,
	})
}

func (s *Server) handleStartSession(w http.ResponseWriter, r *http.Request) {
	var req startSessionRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	bindings := make([]application.SecretBinding, len(req.Secrets))
	for i, b := range req.Secrets {
		bindings[i] = application.SecretBinding{Name: b.Name, Ref: domain.SecretRef{ID: b.SecretID, Scope: b.Scope}}
	}
	argv := append([]string(nil), req.Argv...)
	runnerType := req.RunnerType
	mode := normalizeAPIMode(req.ExecutionMode)
	metadata := map[string]string(nil)
	if req.Profile != "" {
		selection, err := application.ResolveRunProfile(s.p1.Config, req.Profile)
		if err != nil {
			writeError(w, http.StatusUnprocessableEntity, genericErr(err))
			return
		}
		if selection.Profile.AgentType != "" {
			writeError(w, http.StatusUnprocessableEntity, "request rejected")
			return
		}
		if runnerType == "" {
			runnerType = string(selection.RunnerType)
		}
		if mode == "" {
			mode = normalizeAPIMode(selection.Profile.Mode)
		}
		metadata = application.RunProfileToolMetadataForRunner(selection.Name, selection.Profile, selection.RunnerType)
		if len(argv) == 0 {
			argv = append(argv, selection.Profile.Command...)
		}
	}
	result, err := s.p1.StartSession.Execute(r.Context(), application.StartSessionInput{
		TaskID: domain.ID(req.TaskID), Actor: defaultActor(req.Actor), Argv: argv, BaseRef: req.BaseRef,
		Branch: req.Branch, Secrets: bindings, Artifacts: req.Artifacts, ExecutionMode: mode,
		RunnerType: runnerType, Profile: req.Profile, ResourceRef: req.ResourceRef, ToolMetadata: metadata,
	})
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, genericErr(err))
		return
	}
	writeJSON(w, http.StatusCreated, toStartedSessionResponse(result))
}

func (s *Server) handleGetSession(w http.ResponseWriter, r *http.Request) {
	sess, err := s.p1.GetSession.Execute(r.Context(), domain.ID(r.PathValue("id")))
	if err != nil {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	writeJSON(w, http.StatusOK, toSessionResponse(sess))
}

func (s *Server) handleCancelSession(w http.ResponseWriter, r *http.Request) {
	var req cancelSessionRequest
	_ = decodeJSON(r, &req)
	sess, err := s.p1.CancelSession.Execute(r.Context(), application.CancelSessionInput{
		SessionID: domain.ID(r.PathValue("id")), Actor: defaultActor(req.Actor),
	})
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, genericErr(err))
		return
	}
	writeJSON(w, http.StatusOK, toSessionResponse(sess))
}

func (s *Server) handleRetrySession(w http.ResponseWriter, r *http.Request) {
	var req retrySessionRequest
	_ = decodeJSON(r, &req)
	actor := defaultActor(req.Actor)
	sess, err := s.p1.RetrySession.Execute(r.Context(), application.RetrySessionInput{
		PredecessorID: domain.ID(r.PathValue("id")), Actor: actor,
	})
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, genericErr(err))
		return
	}
	// Approval-gated retries stay waiting_approval.
	if sess.Status == domain.SessionStatusWaitingApproval {
		writeJSON(w, http.StatusAccepted, toSessionResponse(sess))
		return
	}
	result, err := s.p1.StartSession.StartExisting(r.Context(), sess.ID, actor)
	if err != nil {
		writeJSON(w, http.StatusAccepted, toSessionResponse(sess))
		return
	}
	writeJSON(w, http.StatusCreated, toSessionResponse(result.Session))
}

func (s *Server) handleGetApproval(w http.ResponseWriter, r *http.Request) {
	a, err := s.p1.GetApproval.Execute(r.Context(), domain.ID(r.PathValue("id")))
	if err != nil {
		writeError(w, http.StatusNotFound, "approval not found")
		return
	}
	writeJSON(w, http.StatusOK, approvalResponse{
		ID: string(a.ID), TaskID: idValue(a.TaskID), SessionID: idValue(a.SessionID),
		Status: string(a.Status), Actor: a.Actor, Comment: a.Comment, CreatedAt: a.CreatedAt.Format(timeRFC),
	})
}

func (s *Server) handleDecideApproval(w http.ResponseWriter, r *http.Request) {
	var req decideApprovalRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	a, err := s.p1.DecideApproval.Execute(r.Context(), application.DecideApprovalInput{
		ApprovalID: domain.ID(r.PathValue("id")), Decision: domain.ApprovalStatus(req.Decision),
		Actor: defaultActor(req.Actor), Comment: req.Comment,
	})
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, genericErr(err))
		return
	}
	writeJSON(w, http.StatusOK, approvalResponse{
		ID: string(a.ID), TaskID: idValue(a.TaskID), SessionID: idValue(a.SessionID),
		Status: string(a.Status), Actor: a.Actor, Comment: a.Comment, CreatedAt: a.CreatedAt.Format(timeRFC),
	})
}

func (s *Server) handleListArtifacts(w http.ResponseWriter, r *http.Request) {
	arts, err := s.p1.ListArtifacts.Execute(r.Context(), domain.ID(r.PathValue("id")))
	if err != nil {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	dtos := make([]artifactResponse, len(arts))
	for i, a := range arts {
		dtos[i] = artifactResponse{
			ID: string(a.ID), SessionID: string(a.SessionID), Name: a.Name,
			SizeBytes: a.SizeBytes, SHA256: a.SHA256, Preview: a.Preview, CreatedAt: a.CreatedAt.Format(timeRFC),
		}
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"artifacts": dtos})
}

func (s *Server) handleListAudit(w http.ResponseWriter, r *http.Request) {
	projectID := r.URL.Query().Get("project_id")
	if projectID == "" {
		writeError(w, http.StatusBadRequest, "project_id query parameter is required")
		return
	}
	events, err := s.p1.ReadAudit.Execute(r.Context(), application.ReadAuditInput{ProjectID: domain.ID(projectID)})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "audit read failed")
		return
	}
	dtos := make([]auditEventResponse, len(events))
	for i, e := range events {
		dtos[i] = auditEventResponse{
			ID: string(e.ID), ProjectID: string(e.ProjectID), TaskID: idValue(e.TaskID),
			SessionID: idValue(e.SessionID), Actor: e.Actor, Action: e.Action, Detail: e.Detail,
			Sequence: e.Sequence, CreatedAt: e.CreatedAt.Format(timeRFC),
		}
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"events": dtos})
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.metricsSnapshot())
}

// genericErr strips adapter-internal detail from application errors, returning a
// safe generic message. It never includes argv, environment, secret references,
// or vault diagnostics.
func genericErr(err error) string {
	return "request rejected"
}
