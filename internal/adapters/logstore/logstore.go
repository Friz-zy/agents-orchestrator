// Package logstore persists redacted session log entries under the owned data directory.
package logstore

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

type Store struct {
	root string
	mu   sync.Mutex
	next map[domain.ID]int64
}

var _ ports.LogStore = (*Store)(nil)

func New(root string) *Store              { return &Store{root: root, next: map[domain.ID]int64{}} }
func (s *Store) path(id domain.ID) string { return filepath.Join(s.root, "logs", string(id)+".jsonl") }

func (s *Store) Append(ctx context.Context, id domain.ID, stream string, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if stream != "stdout" && stream != "stderr" {
		return fmt.Errorf("logstore: invalid stream")
	}
	if len(data) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(s.path(id)), 0o700); err != nil {
		return fmt.Errorf("logstore: create logs dir: %w", err)
	}
	if _, ok := s.next[id]; !ok {
		entries, err := s.readLocked(id, -1)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if e.Offset >= s.next[id] {
				s.next[id] = e.Offset + 1
			}
		}
	}
	e := domain.LogEntry{SessionID: id, Offset: s.next[id], Stream: stream, Data: string(data)}
	s.next[id]++
	b, err := json.Marshal(e)
	if err != nil {
		return fmt.Errorf("logstore: encode entry: %w", err)
	}
	f, err := os.OpenFile(s.path(id), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("logstore: open: %w", err)
	}
	defer f.Close()
	if _, err := f.Write(append(b, '\n')); err != nil {
		return fmt.Errorf("logstore: append: %w", err)
	}
	return f.Sync()
}
func (s *Store) Read(ctx context.Context, id domain.ID, after int64) ([]domain.LogEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readLocked(id, after)
}
func (s *Store) readLocked(id domain.ID, after int64) ([]domain.LogEntry, error) {
	f, err := os.Open(s.path(id))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("logstore: open: %w", err)
	}
	defer f.Close()
	var out []domain.LogEntry
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	for scanner.Scan() {
		var e domain.LogEntry
		if err := json.Unmarshal(scanner.Bytes(), &e); err != nil {
			return nil, fmt.Errorf("logstore: corrupt entry: %w", err)
		}
		if e.Offset > after {
			out = append(out, e)
		}
	}
	return out, scanner.Err()
}
