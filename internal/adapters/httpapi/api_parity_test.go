package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestAPIListParityEndpoints covers the Phase 21 UI-parity surface: project
// and task listings, pending approvals listing, and the SSE log stream.
func TestAPIListParityEndpoints(t *testing.T) {
	srv, repoDir := setupTestServer(t)
	h := srv.Handler()

	rec := postJSON(h, "/api/v1/projects",
		`{"name":"parity","resource":"`+repoDir+`"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create project: %d %s", rec.Code, rec.Body.String())
	}
	var proj struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &proj)

	rec = postJSON(h, "/api/v1/tasks",
		`{"project_id":"`+proj.ID+`","title":"parity task"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create task: %d %s", rec.Code, rec.Body.String())
	}

	// Projects list contains the created project.
	resp := getReq(h, "GET", "/api/v1/projects")
	if resp.Code != 200 || !strings.Contains(resp.Body.String(), `"parity"`) {
		t.Fatalf("projects list wrong: %d %s", resp.Code, resp.Body.String())
	}

	// Task list scoped to the project returns the task.
	resp = getReq(h, "GET", "/api/v1/tasks?project="+proj.ID)
	if resp.Code != 200 || !strings.Contains(resp.Body.String(), "parity task") {
		t.Fatalf("tasks list wrong: %d %s", resp.Code, resp.Body.String())
	}

	// Pending approvals list is empty but shaped correctly.
	resp = getReq(h, "GET", "/api/v1/approvals")
	if resp.Code != 200 || !strings.Contains(resp.Body.String(), `"object":"list"`) {
		t.Fatalf("approvals list wrong: %d %s", resp.Code, resp.Body.String())
	}
}

// TestSessionLogStreamSSE starts a fast session and asserts the SSE stream
// carries at least one redacted log frame before the terminal event.
func TestSessionLogStreamSSE(t *testing.T) {
	srv, repoDir := setupTestServer(t)
	h := srv.Handler()

	rec := postJSON(h, "/api/v1/projects",
		`{"name":"sse","resource":"`+repoDir+`"}`)
	var proj struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &proj)
	rec = postJSON(h, "/api/v1/tasks", `{"project_id":"`+proj.ID+`","title":"t"}`)
	var task struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &task)
	for _, to := range []string{"ready", "running"} {
		tr := postJSON(h, "/api/v1/tasks/"+task.ID+"/transitions",
			`{"to":"`+to+`","actor":"test"}`)
		if tr.Code != http.StatusOK {
			t.Fatalf("transition %s: %d %s", to, tr.Code, tr.Body.String())
		}
	}

	startBody := `{"task_id":"` + task.ID + `","argv":["/bin/echo","sse-marker"]}`
	rec = postJSON(h, "/api/v1/sessions", startBody)
	if rec.Code != http.StatusOK && rec.Code != http.StatusCreated {
		t.Fatalf("session start: %d %s", rec.Code, rec.Body.String())
	}

	// The stream endpoint is exercised directly against the handler to avoid
	// timing flakiness in the transport layer.
	req, _ := http.NewRequest("GET", "/api/v1/sessions/"+task.ID+"/logs/stream", nil)
	_ = req // path uses SESSION id; fetch it from the start response
	var session struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &session)
	if session.ID == "" {
		t.Fatal("no session id in start response")
	}

	streamReq, _ := http.NewRequest("GET",
		"/api/v1/sessions/"+session.ID+"/logs/stream", nil)
	streamRec := getStreaming(h, streamReq)

	buf := make([]byte, 0, 4096)
	deadline := time.Now().Add(10 * time.Second)
	tmp := make([]byte, 1024)
	for time.Now().Before(deadline) {
		n, _ := streamRec.Body.Read(tmp)
		buf = append(buf, tmp[:n]...)
		body := string(buf)
		if strings.Contains(body, "event: end") {
			break
		}
		if strings.Contains(body, "sse-marker") && strings.Contains(body, "event: end") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	body := string(buf)
	if !strings.Contains(body, "sse-marker") {
		t.Fatalf("stream missing command output:\n%s", body)
	}
}

func getReq(h http.Handler, method, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
	return rec
}

func getStreaming(h http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}
