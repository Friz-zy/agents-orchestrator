package discovery_test

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/rzv/agents-orchestrator/internal/discovery"
	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/storage"
)

type dtestStore struct {
	storage.Store
	projects  map[string]*domain.Project
	resources []*domain.ProjectResource
}

func (ts *dtestStore) GetProject(_ context.Context, id string) (*domain.Project, error) {
	p, ok := ts.projects[id]
	if !ok {
		return nil, sql.ErrNoRows
	}
	return p, nil
}

func (ts *dtestStore) CreateProject(_ context.Context, project *domain.Project) error {
	ts.projects[project.ID] = project
	return nil
}

func (ts *dtestStore) FindResourceByURI(_ context.Context, _ domain.ResourceType, uri string) (*domain.ProjectResource, error) {
	for _, r := range ts.resources {
		if r.URI == uri {
			return r, nil
		}
	}
	return nil, sql.ErrNoRows
}

func (ts *dtestStore) CreateResource(_ context.Context, resource *domain.ProjectResource) error {
	ts.resources = append(ts.resources, resource)
	return nil
}

func (ts *dtestStore) GetProjectChain(_ context.Context, id string) ([]*domain.Project, error) {
	p, ok := ts.projects[id]
	if !ok {
		return nil, sql.ErrNoRows
	}
	return []*domain.Project{p}, nil
}

func newDStore() *dtestStore {
	return &dtestStore{projects: make(map[string]*domain.Project)}
}

func TestResolveProjectViaMarkerFile(t *testing.T) {
	store := newDStore()
	store.projects["my-app"] = &domain.Project{ID: "my-app", Name: "My App"}

	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, ".agents"), 0755)
	os.WriteFile(filepath.Join(dir, ".agents", "project-id"), []byte("my-app\n"), 0644)

	project, err := discovery.ResolveProject(context.Background(), store, dir)
	if err != nil {
		t.Fatalf("ResolveProject() error = %v", err)
	}
	if project.ID != "my-app" {
		t.Errorf("ID = %q, want my-app", project.ID)
	}
}

func TestResolveProjectViaDBLookup(t *testing.T) {
	store := newDStore()
	store.projects["found-via-db"] = &domain.Project{ID: "found-via-db", Name: "Found"}
	repoDir := t.TempDir() + "/repo"
	os.MkdirAll(repoDir, 0755)
	store.resources = append(store.resources, &domain.ProjectResource{
		ID: "r1", ProjectID: "found-via-db", Type: domain.ResourceTypeGitRepo, URI: repoDir,
	})

	project, err := discovery.ResolveProject(context.Background(), store, repoDir)
	if err != nil {
		t.Fatalf("ResolveProject() error = %v", err)
	}
	if project.ID != "found-via-db" {
		t.Errorf("ID = %q, want found-via-db", project.ID)
	}
}

func TestResolveProjectAutoCreate(t *testing.T) {
	store := newDStore()
	dir := t.TempDir() + "/my-repo"
	os.MkdirAll(filepath.Join(dir, ".agents"), 0755)

	project, err := discovery.ResolveProject(context.Background(), store, dir)
	if err != nil {
		t.Fatalf("ResolveProject() error = %v", err)
	}
	if project.ID != "my-repo" {
		t.Errorf("ID = %q, want my-repo", project.ID)
	}

	data, err := os.ReadFile(filepath.Join(dir, ".agents", "project-id"))
	if err != nil {
		t.Fatalf("marker file not written: %v", err)
	}
	if string(data) != "my-repo\n" {
		t.Errorf("marker content = %q, want my-repo\\n", string(data))
	}
}

func TestSanitizeSlug(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"My-App", "my-app"},
		{"Hello World", "hello-world"},
		{"test@repo#1", "testrepo1"},
		{"UPPER CASE", "upper-case"},
		{"", "project"},
		{"!!!", "project"},
	}
	for _, tt := range tests {
		result := discovery.SanitizeSlugForTest(tt.input)
		if result != tt.expected {
			t.Errorf("sanitizeSlug(%q) = %q, want %q", tt.input, result, tt.expected)
		}
	}
}
