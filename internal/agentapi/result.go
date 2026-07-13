package agentapi

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const maxResultSize = 1 << 20

type ResultFile struct {
	SessionID      string        `json:"session_id"`
	TaskID         string        `json:"task_id"`
	Status         string        `json:"status"`
	Summary        string        `json:"summary,omitempty"`
	ExitCode       *int          `json:"exit_code,omitempty"`
	Artifacts      []ArtifactRef `json:"artifacts,omitempty"`
	Comments       []string      `json:"comments,omitempty"`
	IdempotencyKey string        `json:"idempotency_key,omitempty"`
	Nonce          string        `json:"nonce,omitempty"`
	HMAC           string        `json:"hmac,omitempty"`
}

type ArtifactRef struct {
	Path string `json:"path"`
	Type string `json:"type"`
	Name string `json:"name"`
}

type ResultFileManager struct {
	dataDir    string
	signingKey []byte
}

func NewResultFileManager(dataDir string, signingKey []byte) *ResultFileManager {
	return &ResultFileManager{dataDir: dataDir, signingKey: signingKey}
}

func (m *ResultFileManager) Write(sessionID, taskID, projectID string, result *ResultFile) (string, error) {
	dir := filepath.Join(m.dataDir, "projects", projectID, "results")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", fmt.Errorf("create results dir: %w", err)
	}

	result.SessionID = sessionID
	result.TaskID = taskID

	key := result.IdempotencyKey
	if key == "" {
		key = sessionID
	}
	result.IdempotencyKey = key

	path := filepath.Join(dir, sessionID+".json")

	if existing, err := readResultFileRaw(path); err == nil && existing.IdempotencyKey == key {
		return path, nil
	}

	if m.signingKey != nil && len(m.signingKey) > 0 {
		nonce, err := m.computeNonce(sessionID)
		if err != nil {
			return "", err
		}
		result.Nonce = nonce
		result.HMAC = m.computeHMAC(result)
	}

	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return "", fmt.Errorf("marshal result: %w", err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		return "", fmt.Errorf("write result: %w", err)
	}
	return path, nil
}

func (m *ResultFileManager) Read(sessionID, projectID string) (*ResultFile, error) {
	path := filepath.Join(m.dataDir, "projects", projectID, "results", sessionID+".json")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read result: %w", err)
	}
	var rf ResultFile
	if err := json.Unmarshal(data, &rf); err != nil {
		return nil, fmt.Errorf("parse result: %w", err)
	}
	if rf.HMAC != "" && m.signingKey != nil {
		expected := m.computeHMAC(&rf)
		if !hmac.Equal([]byte(rf.HMAC), []byte(expected)) {
			return nil, fmt.Errorf("result file HMAC mismatch")
		}
	}
	return &rf, nil
}

func readResultFileRaw(path string) (*ResultFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var rf ResultFile
	if err := json.Unmarshal(data, &rf); err != nil {
		return nil, err
	}
	return &rf, nil
}

func (m *ResultFileManager) computeNonce(sessionID string) (string, error) {
	mac := hmac.New(sha256.New, m.signingKey)
	mac.Write([]byte(sessionID + ":nonce"))
	return hex.EncodeToString(mac.Sum(nil))[:16], nil
}

func (m *ResultFileManager) computeHMAC(rf *ResultFile) string {
	mac := hmac.New(sha256.New, m.signingKey)
	payload := fmt.Sprintf("%s:%s:%s:%s", rf.SessionID, rf.TaskID, rf.Status, rf.Nonce)
	mac.Write([]byte(payload))
	return hex.EncodeToString(mac.Sum(nil))
}

func ValidateResultSchema(data []byte, worktreePath string) error {
	if len(data) > maxResultSize {
		return fmt.Errorf("result exceeds max size %d bytes (got %d)", maxResultSize, len(data))
	}
	var rf ResultFile
	if err := json.Unmarshal(data, &rf); err != nil {
		return fmt.Errorf("invalid JSON: %w", err)
	}
	if rf.SessionID == "" {
		return fmt.Errorf("session_id is required")
	}
	if rf.TaskID == "" {
		return fmt.Errorf("task_id is required")
	}
	if rf.Status == "" {
		return fmt.Errorf("status is required")
	}
	validStatuses := map[string]bool{
		"success": true, "failure": true, "needs_input": true,
		"approval_requested": true, "canceled": true, "timed_out": true,
		"unknown": true,
	}
	if !validStatuses[rf.Status] {
		return fmt.Errorf("invalid status: %s", rf.Status)
	}
	for _, art := range rf.Artifacts {
		if err := validateArtifactPath(art.Path, worktreePath); err != nil {
			return err
		}
	}
	return nil
}

func validateArtifactPath(path, worktreePath string) error {
	if path == "" {
		return fmt.Errorf("artifact path is empty")
	}
	if filepath.IsAbs(path) {
		return fmt.Errorf("artifact path must be relative, got absolute: %s", path)
	}
	if strings.Contains(path, "..") {
		return fmt.Errorf("artifact path escapes sandbox: %s", path)
	}
	if worktreePath == "" {
		return nil
	}
	absWorktree, err := filepath.Abs(worktreePath)
	if err != nil {
		return fmt.Errorf("resolve worktree path: %w", err)
	}
	absResolved, err := filepath.Abs(filepath.Join(absWorktree, path))
	if err != nil {
		return fmt.Errorf("resolve artifact path: %w", err)
	}
	rel, err := filepath.Rel(absWorktree, absResolved)
	if err != nil {
		return fmt.Errorf("rel artifact path: %w", err)
	}
	if strings.HasPrefix(rel, "..") {
		return fmt.Errorf("artifact path escapes worktree: %s", path)
	}
	return nil
}
