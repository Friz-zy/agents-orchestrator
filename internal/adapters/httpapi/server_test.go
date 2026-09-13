package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rzv/agents-orchestrator/internal/bootstrap"
	"github.com/rzv/agents-orchestrator/internal/config/v1"
	"github.com/rzv/agents-orchestrator/internal/domain"
)

func setupTestServer(t *testing.T) (*Server, string) {
	t.Helper()
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	repoDir := filepath.Join(root, "repo")
	if err := os.MkdirAll(repoDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "README"), []byte("test\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, repoDir, "init")
	runGit(t, repoDir, "config", "user.email", "test@test")
	runGit(t, repoDir, "config", "user.name", "test")
	runGit(t, repoDir, "add", "-A")
	runGit(t, repoDir, "commit", "-m", "init")

	container, err := bootstrap.New(bootstrap.Options{DataDir: dataDir})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := container.Init.Execute(context.Background()); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(dataDir, "config.yaml")
	config, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := v1.DecodeYAMLStrict(config)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Runner.Type = "shell"
	cfg.Run.DefaultProfile = "api-shell"
	cfg.Run.Profiles = map[string]v1.RunProfile{"api-shell": {
		Runner: "shell", Command: []string{"/bin/echo"}, Mode: "current_worktree",
	}}
	config, err = v1.MarshalYAML(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, config, 0o600); err != nil {
		t.Fatal(err)
	}
	p1, err := container.Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p1.Store.Close() })
	logger := slog.New(slog.NewTextHandler(&bytes.Buffer{}, &slog.HandlerOptions{Level: slog.LevelError}))
	srv := New(p1, "127.0.0.1:0", logger)
	return srv, repoDir
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
	}
}

func TestHealthEndpoint(t *testing.T) {
	srv, _ := setupTestServer(t)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/health", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("health status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestProjectTaskSessionFlow(t *testing.T) {
	srv, repoDir := setupTestServer(t)
	h := srv.Handler()

	body := `{"name":"test-project","resource":"` + repoDir + `"}`
	rec := postJSON(h, "/api/v1/projects", body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create project: status=%d body=%s", rec.Code, rec.Body.String())
	}
	var proj projectResponse
	json.Unmarshal(rec.Body.Bytes(), &proj)
	if proj.ID == "" {
		t.Fatal("empty project id")
	}

	rec = postJSON(h, "/api/v1/tasks", `{"project_id":"`+proj.ID+`","title":"test task"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create task: status=%d body=%s", rec.Code, rec.Body.String())
	}
	var task taskResponse
	json.Unmarshal(rec.Body.Bytes(), &task)
	if task.ID == "" {
		t.Fatal("empty task id")
	}

	rec = postJSON(h, "/api/v1/tasks/"+task.ID+"/transitions", `{"to":"ready"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("transition task: status=%d body=%s", rec.Code, rec.Body.String())
	}

	rec = postJSON(h, "/api/v1/sessions", `{"task_id":"`+task.ID+`","argv":["echo","hello"]}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("start session: status=%d body=%s", rec.Code, rec.Body.String())
	}
	var sess sessionResponse
	json.Unmarshal(rec.Body.Bytes(), &sess)
	if sess.ID == "" {
		t.Fatal("empty session id")
	}
}

func TestProjectlessRunEndpointUsesExplicitNonGitCurrentMode(t *testing.T) {
	srv, _ := setupTestServer(t)
	plain, err := os.MkdirTemp("/tmp", "agents-http-nongit-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(plain) })
	rec := postJSON(srv.Handler(), "/api/v1/run", `{"working_dir":"`+plain+`","profile":"api-shell","request":"hello"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("projectless run: status=%d body=%s", rec.Code, rec.Body.String())
	}
	for _, want := range []string{`"workspace_kind":"non-git"`, `"resource_type":"local_dir"`, `"execution_mode":"current_worktree"`, `"discovery_kind":"created"`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Fatalf("projectless response missing %s: %s", want, rec.Body.String())
		}
	}
}

func TestAuditEndpoint(t *testing.T) {
	srv, repoDir := setupTestServer(t)
	h := srv.Handler()

	body := `{"name":"audit-test","resource":"` + repoDir + `"}`
	rec := postJSON(h, "/api/v1/projects", body)
	var proj projectResponse
	json.Unmarshal(rec.Body.Bytes(), &proj)

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/audit-events?project_id="+proj.ID, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("audit list: status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestMetricsEndpoint(t *testing.T) {
	srv, _ := setupTestServer(t)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("metrics: status=%d", rec.Code)
	}
}

func TestAttachTokenSingleUse(t *testing.T) {
	store := newAttachTokenStore()
	sid := domain.ID("sess_test")
	token, err := store.Issue(sid)
	if err != nil {
		t.Fatal(err)
	}
	if !store.Consume(token, sid) {
		t.Fatal("first consume should succeed")
	}
	if store.Consume(token, sid) {
		t.Fatal("second consume should fail (single-use)")
	}
	if store.Consume(token, domain.ID("sess_other")) {
		t.Fatal("wrong session should fail")
	}
}

func TestUnknownFieldsRejected(t *testing.T) {
	srv, _ := setupTestServer(t)
	rec := postJSON(srv.Handler(), "/api/v1/projects", `{"name":"x","resource":"/tmp","extra_field":"bad"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unknown field, got %d", rec.Code)
	}
}

func TestMissingProjectIDRejected(t *testing.T) {
	srv, _ := setupTestServer(t)
	rec := httptest.NewRecorder()
	h := srv.Handler()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/audit-events", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing project_id, got %d", rec.Code)
	}
}

func postJSON(h http.Handler, path, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader([]byte(body)))
	req.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(rec, req)
	return rec
}
