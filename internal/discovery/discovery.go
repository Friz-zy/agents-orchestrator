package discovery

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/rzv/agents-orchestrator/internal/domain"
	idpkg "github.com/rzv/agents-orchestrator/internal/id"
	"github.com/rzv/agents-orchestrator/internal/storage"
)

func ResolveProject(ctx context.Context, store storage.Store, cwd string) (*domain.Project, error) {
	slug, err := readMarkerFile(cwd)
	if err == nil && slug != "" {
		project, err := store.GetProject(ctx, slug)
		if err == nil {
			return project, nil
		}
	}

	slug, err = readGitConfig(cwd)
	if err == nil && slug != "" {
		project, err := store.GetProject(ctx, slug)
		if err == nil {
			return project, nil
		}
	}

	resource, err := store.FindResourceByURI(ctx, domain.ResourceTypeGitRepo, cwd)
	if err == nil {
		return store.GetProject(ctx, resource.ProjectID)
	}

	project, err := autoCreateProject(ctx, store, cwd)
	if err != nil {
		return nil, fmt.Errorf("auto-create project: %w", err)
	}

	_ = writeMarkerFile(cwd, project.ID)
	_ = writeGitConfig(cwd, project.ID)

	rid, idErr := idpkg.New()
	if idErr == nil {
		resource := &domain.ProjectResource{
			ID:        rid,
			ProjectID: project.ID,
			Type:      domain.ResourceTypeGitRepo,
			Name:      filepath.Base(cwd),
			URI:       cwd,
			CreatedAt: time.Now().UTC(),
		}
		_ = store.CreateResource(ctx, resource)
	}

	return project, nil
}

func readMarkerFile(cwd string) (string, error) {
	data, err := os.ReadFile(filepath.Join(cwd, ".agents", "project-id"))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(data)), nil
}

func writeMarkerFile(cwd, slug string) error {
	dir := filepath.Join(cwd, ".agents")
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "project-id"), []byte(slug+"\n"), 0644)
}

func readGitConfig(cwd string) (string, error) {
	cmd := exec.Command("git", "config", "agents.projectId")
	cmd.Dir = cwd
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func writeGitConfig(cwd, slug string) error {
	cmd := exec.Command("git", "config", "agents.projectId", slug)
	cmd.Dir = cwd
	return cmd.Run()
}

func autoCreateProject(ctx context.Context, store storage.Store, cwd string) (*domain.Project, error) {
	slug := sanitizeSlug(filepath.Base(cwd))

	_, err := store.GetProject(ctx, slug)
	if err == nil {
		slug = slug + "-" + shortID()
	} else if err != sql.ErrNoRows {
		return nil, err
	}

	project := &domain.Project{
		ID:        slug,
		Name:      filepath.Base(cwd),
		CreatedBy: "system",
		CreatedAt: time.Now().UTC(),
		UpdatedAt: time.Now().UTC(),
	}
	if err := store.CreateProject(ctx, project); err != nil {
		return nil, fmt.Errorf("create project: %w", err)
	}
	return project, nil
}

func sanitizeSlug(name string) string {
	name = strings.ToLower(name)
	name = strings.ReplaceAll(name, " ", "-")
	result := strings.Builder{}
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			result.WriteRune(r)
		}
	}
	s := result.String()
	if s == "" {
		return "project"
	}
	return s
}

func SanitizeSlugForTest(name string) string {
	return sanitizeSlug(name)
}

func shortID() string {
	id, err := idpkg.New()
	if err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano()%100000)
	}
	if len(id) > 8 {
		return id[len(id)-8:]
	}
	return id
}
