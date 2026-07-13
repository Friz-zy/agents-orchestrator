package agentapi

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestResultFileWriteReadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	key := []byte("signing-key-32-bytes-long!!")
	mgr := NewResultFileManager(dir, key)

	rf := &ResultFile{
		Status:   "success",
		Summary:  "All tests pass",
		ExitCode: intPtr(0),
		Artifacts: []ArtifactRef{
			{Path: "out.txt", Type: "file", Name: "output"},
		},
	}

	path, err := mgr.Write("sess-1", "task-1", "proj-1", rf)
	if err != nil {
		t.Fatalf("Write returned error: %v", err)
	}
	if path == "" {
		t.Fatal("Write returned empty path")
	}

	read, err := mgr.Read("sess-1", "proj-1")
	if err != nil {
		t.Fatalf("Read returned error: %v", err)
	}
	if read.SessionID != "sess-1" {
		t.Errorf("SessionID = %q, want sess-1", read.SessionID)
	}
	if read.TaskID != "task-1" {
		t.Errorf("TaskID = %q, want task-1", read.TaskID)
	}
	if read.Status != "success" {
		t.Errorf("Status = %q, want success", read.Status)
	}
	if read.Summary != "All tests pass" {
		t.Errorf("Summary = %q", read.Summary)
	}
	if read.ExitCode == nil || *read.ExitCode != 0 {
		t.Errorf("ExitCode = %v, want 0", read.ExitCode)
	}
	if read.HMAC == "" {
		t.Error("HMAC is empty")
	}
	if read.Nonce == "" {
		t.Error("Nonce is empty")
	}
	if read.IdempotencyKey != "sess-1" {
		t.Errorf("IdempotencyKey = %q, want sess-1 (defaults to session_id)", read.IdempotencyKey)
	}
}

func TestResultFileHMACTamperDetection(t *testing.T) {
	dir := t.TempDir()
	key := []byte("signing-key-32-bytes-long!!")
	mgr := NewResultFileManager(dir, key)

	rf := &ResultFile{Status: "success"}
	path, err := mgr.Write("sess-1", "task-1", "proj-1", rf)
	if err != nil {
		t.Fatalf("Write returned error: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile returned error: %v", err)
	}
	tampered := make([]byte, len(data))
	copy(tampered, data)
	tampered[0] = 'x'
	if err := os.WriteFile(path, tampered, 0600); err != nil {
		t.Fatalf("WriteFile returned error: %v", err)
	}

	_, err = mgr.Read("sess-1", "proj-1")
	if err == nil {
		t.Fatal("Read should fail on tampered file")
	}
}

func TestResultFileNilSigningKey(t *testing.T) {
	dir := t.TempDir()
	mgr := NewResultFileManager(dir, nil)

	rf := &ResultFile{Status: "success"}
	path, err := mgr.Write("sess-1", "task-1", "proj-1", rf)
	if err != nil {
		t.Fatalf("Write returned error: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile returned error: %v", err)
	}
	var result ResultFile
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatalf("Unmarshal returned error: %v", err)
	}
	if result.HMAC != "" {
		t.Error("HMAC should be empty when signing key is nil")
	}

	read, err := mgr.Read("sess-1", "proj-1")
	if err != nil {
		t.Fatalf("Read returned error: %v", err)
	}
	if read.Status != "success" {
		t.Errorf("Status = %q, want success", read.Status)
	}
}

func TestResultFileEmptySigningKey(t *testing.T) {
	dir := t.TempDir()
	mgr := NewResultFileManager(dir, []byte{})

	rf := &ResultFile{Status: "success"}
	_, err := mgr.Write("sess-1", "task-1", "proj-1", rf)
	if err != nil {
		t.Fatalf("Write returned error: %v", err)
	}

	read, err := mgr.Read("sess-1", "proj-1")
	if err != nil {
		t.Fatalf("Read returned error: %v", err)
	}
	if read.HMAC != "" {
		t.Error("HMAC should be empty when signing key is empty")
	}
}

func TestValidateResultSchemaValid(t *testing.T) {
	data := []byte(`{"session_id":"s-1","task_id":"t-1","status":"success"}`)
	if err := ValidateResultSchema(data, ""); err != nil {
		t.Fatalf("ValidateResultSchema returned error: %v", err)
	}
}

func TestValidateResultSchemaAllStatuses(t *testing.T) {
	for _, status := range []string{"success", "failure", "needs_input", "approval_requested", "canceled", "timed_out", "unknown"} {
		data := []byte(`{"session_id":"s-1","task_id":"t-1","status":"` + status + `"}`)
		if err := ValidateResultSchema(data, ""); err != nil {
			t.Errorf("ValidateResultSchema returned error for status %q: %v", status, err)
		}
	}
}

func TestValidateResultSchemaMissingSessionID(t *testing.T) {
	data := []byte(`{"task_id":"t-1","status":"success"}`)
	err := ValidateResultSchema(data, "")
	if err == nil {
		t.Fatal("ValidateResultSchema should fail for missing session_id")
	}
}

func TestValidateResultSchemaMissingTaskID(t *testing.T) {
	data := []byte(`{"session_id":"s-1","status":"success"}`)
	err := ValidateResultSchema(data, "")
	if err == nil {
		t.Fatal("ValidateResultSchema should fail for missing task_id")
	}
}

func TestValidateResultSchemaMissingStatus(t *testing.T) {
	data := []byte(`{"session_id":"s-1","task_id":"t-1"}`)
	err := ValidateResultSchema(data, "")
	if err == nil {
		t.Fatal("ValidateResultSchema should fail for missing status")
	}
}

func TestValidateResultSchemaInvalidStatus(t *testing.T) {
	data := []byte(`{"session_id":"s-1","task_id":"t-1","status":"bogus"}`)
	err := ValidateResultSchema(data, "")
	if err == nil {
		t.Fatal("ValidateResultSchema should fail for invalid status")
	}
}

func TestValidateResultSchemaLegacyStatusRejected(t *testing.T) {
	for _, status := range []string{"succeeded", "failed", "needs_review", "waiting_for_input"} {
		data := []byte(`{"session_id":"s-1","task_id":"t-1","status":"` + status + `"}`)
		if err := ValidateResultSchema(data, ""); err == nil {
			t.Errorf("legacy status %q should be rejected by ADR-004 schema", status)
		}
	}
}

func TestValidateResultSchemaInvalidJSON(t *testing.T) {
	data := []byte(`{not valid json`)
	err := ValidateResultSchema(data, "")
	if err == nil {
		t.Fatal("ValidateResultSchema should fail for invalid JSON")
	}
}

func TestValidateResultSchemaTooLarge(t *testing.T) {
	big := make([]byte, maxResultSize+1)
	for i := range big {
		big[i] = 'a'
	}
	err := ValidateResultSchema(big, "")
	if err == nil {
		t.Fatal("ValidateResultSchema should reject results larger than max size")
	}
}

func TestValidateResultSchemaPathTraversal(t *testing.T) {
	dir := t.TempDir()
	data := []byte(`{"session_id":"s-1","task_id":"t-1","status":"success","artifacts":[{"path":"../../../etc/passwd","type":"file","name":"bad"}]}`)
	err := ValidateResultSchema(data, dir)
	if err == nil {
		t.Fatal("ValidateResultSchema should fail for path traversal")
	}
}

func TestValidateResultSchemaAbsoluteRejected(t *testing.T) {
	dir := t.TempDir()
	data := []byte(`{"session_id":"s-1","task_id":"t-1","status":"success","artifacts":[{"path":"/tmp/output.txt","type":"file","name":"output"}]}`)
	err := ValidateResultSchema(data, dir)
	if err == nil {
		t.Fatal("ValidateResultSchema should fail for absolute artifact path")
	}
}

func TestValidateResultSchemaSafeRelativePath(t *testing.T) {
	dir := t.TempDir()
	data := []byte(`{"session_id":"s-1","task_id":"t-1","status":"success","artifacts":[{"path":"outputs/output.txt","type":"file","name":"output"}]}`)
	if err := ValidateResultSchema(data, dir); err != nil {
		t.Fatalf("ValidateResultSchema returned error for safe relative path: %v", err)
	}
}

func TestValidateResultSchemaPathEscapesWorktree(t *testing.T) {
	dir := t.TempDir()
	// "subdir" alone is fine, but ensure a resolved escape is caught even though
	// the literal contains no ".." after cleaning through a symlink-like join.
	data := []byte(`{"session_id":"s-1","task_id":"t-1","status":"success","artifacts":[{"path":"subdir/../../../etc/passwd","type":"file","name":"bad"}]}`)
	err := ValidateResultSchema(data, dir)
	if err == nil {
		t.Fatal("ValidateResultSchema should fail for path escaping worktree")
	}
}

func TestResultFileReadNotFound(t *testing.T) {
	dir := t.TempDir()
	mgr := NewResultFileManager(dir, nil)
	_, err := mgr.Read("nonexistent", "proj-1")
	if err == nil {
		t.Fatal("Read should fail for nonexistent file")
	}
}

func TestResultFileProjectDirIsolation(t *testing.T) {
	dir := t.TempDir()
	mgr := NewResultFileManager(dir, nil)

	rf1 := &ResultFile{Status: "success", Summary: "project A"}
	_, err := mgr.Write("sess-1", "task-1", "proj-a", rf1)
	if err != nil {
		t.Fatalf("Write proj-a returned error: %v", err)
	}

	rf2 := &ResultFile{Status: "failure", Summary: "project B"}
	_, err = mgr.Write("sess-1", "task-2", "proj-b", rf2)
	if err != nil {
		t.Fatalf("Write proj-b returned error: %v", err)
	}

	readA, err := mgr.Read("sess-1", "proj-a")
	if err != nil {
		t.Fatalf("Read proj-a returned error: %v", err)
	}
	if readA.Summary != "project A" {
		t.Errorf("proj-a summary = %q, want 'project A'", readA.Summary)
	}

	readB, err := mgr.Read("sess-1", "proj-b")
	if err != nil {
		t.Fatalf("Read proj-b returned error: %v", err)
	}
	if readB.Summary != "project B" {
		t.Errorf("proj-b summary = %q, want 'project B'", readB.Summary)
	}

	existsA := filepath.Join(dir, "projects", "proj-a", "results", "sess-1.json")
	existsB := filepath.Join(dir, "projects", "proj-b", "results", "sess-1.json")
	if _, err := os.Stat(existsA); err != nil {
		t.Errorf("proj-a file missing: %v", err)
	}
	if _, err := os.Stat(existsB); err != nil {
		t.Errorf("proj-b file missing: %v", err)
	}
}

func TestResultFileWriteIdempotentSameKey(t *testing.T) {
	dir := t.TempDir()
	mgr := NewResultFileManager(dir, nil)

	rf1 := &ResultFile{Status: "success", Summary: "first"}
	path1, err := mgr.Write("sess-1", "task-1", "proj-1", rf1)
	if err != nil {
		t.Fatalf("Write 1 returned error: %v", err)
	}

	// Second write for the same session defaults to session_id key — must not overwrite.
	rf2 := &ResultFile{Status: "failure", Summary: "second"}
	path2, err := mgr.Write("sess-1", "task-1", "proj-1", rf2)
	if err != nil {
		t.Fatalf("Write 2 returned error: %v", err)
	}
	if path1 != path2 {
		t.Errorf("idempotent write returned different paths: %q vs %q", path1, path2)
	}

	read, err := mgr.Read("sess-1", "proj-1")
	if err != nil {
		t.Fatalf("Read returned error: %v", err)
	}
	if read.Summary != "first" {
		t.Errorf("idempotent write overwrote content: Summary = %q, want 'first'", read.Summary)
	}
	if read.Status != "success" {
		t.Errorf("idempotent write overwrote content: Status = %q, want 'success'", read.Status)
	}
}

func TestResultFileWriteIdempotentExplicitKey(t *testing.T) {
	dir := t.TempDir()
	mgr := NewResultFileManager(dir, nil)

	rf1 := &ResultFile{Status: "success", Summary: "first", IdempotencyKey: "k-1"}
	if _, err := mgr.Write("sess-1", "task-1", "proj-1", rf1); err != nil {
		t.Fatalf("Write 1 returned error: %v", err)
	}

	rf2 := &ResultFile{Status: "failure", Summary: "second", IdempotencyKey: "k-1"}
	if _, err := mgr.Write("sess-1", "task-1", "proj-1", rf2); err != nil {
		t.Fatalf("Write 2 returned error: %v", err)
	}

	read, err := mgr.Read("sess-1", "proj-1")
	if err != nil {
		t.Fatalf("Read returned error: %v", err)
	}
	if read.Summary != "first" {
		t.Errorf("same idempotency key should not overwrite: Summary = %q, want 'first'", read.Summary)
	}
}

func TestResultFileWriteDifferentKeyOverwrites(t *testing.T) {
	dir := t.TempDir()
	mgr := NewResultFileManager(dir, nil)

	rf1 := &ResultFile{Status: "success", Summary: "first", IdempotencyKey: "k-1"}
	if _, err := mgr.Write("sess-1", "task-1", "proj-1", rf1); err != nil {
		t.Fatalf("Write 1 returned error: %v", err)
	}

	rf2 := &ResultFile{Status: "failure", Summary: "second", IdempotencyKey: "k-2"}
	if _, err := mgr.Write("sess-1", "task-1", "proj-1", rf2); err != nil {
		t.Fatalf("Write 2 returned error: %v", err)
	}

	read, err := mgr.Read("sess-1", "proj-1")
	if err != nil {
		t.Fatalf("Read returned error: %v", err)
	}
	if read.Summary != "second" {
		t.Errorf("different idempotency key should overwrite: Summary = %q, want 'second'", read.Summary)
	}
}

func intPtr(i int) *int { return &i }
