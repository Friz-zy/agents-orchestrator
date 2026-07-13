package logs

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/rzv/agents-orchestrator/internal/domain"
	idpkg "github.com/rzv/agents-orchestrator/internal/id"
	"github.com/rzv/agents-orchestrator/internal/storage"
)

type StreamWriter struct {
	store        storage.Store
	sessionID    string
	mu           sync.Mutex
	sequence     int
	redactor     *Redactor
	recordStdin  bool
	rawRetention bool
	rawPath      string
	rawFile      *os.File
}

func NewStreamWriter(store storage.Store, sessionID string, redactor *Redactor, recordStdin bool) *StreamWriter {
	return &StreamWriter{
		store:       store,
		sessionID:   sessionID,
		redactor:    redactor,
		recordStdin: recordStdin,
	}
}

// SetRawRetention enables or disables retention of unredacted raw log
// content. When enabled, unredacted content is appended to the raw log file
// configured via SetRawLogPath, in addition to the redacted content stored in
// the stream record store.
func (w *StreamWriter) SetRawRetention(enabled bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.rawRetention = enabled
}

// SetRawLogPath configures the file path used to retain unredacted raw log
// content when raw retention is enabled.
func (w *StreamWriter) SetRawLogPath(path string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.rawPath = path
}

// Close releases any resources held by the writer, such as the raw log file.
func (w *StreamWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.rawFile != nil {
		err := w.rawFile.Close()
		w.rawFile = nil
		return err
	}
	return nil
}

func (w *StreamWriter) Write(ctx context.Context, streamType domain.StreamType, content string) error {
	if streamType == domain.StreamTypeStdin && !w.recordStdin {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()

	rawContent := content
	redacted := false
	if w.redactor != nil {
		redactedContent := w.redactor.Redact(content)
		if redactedContent != content {
			content = redactedContent
			redacted = true
		}
	}

	if w.rawRetention && w.rawPath != "" {
		if err := w.appendRaw(rawContent); err != nil {
			return fmt.Errorf("write raw log: %w", err)
		}
	}

	w.sequence++
	id, _ := idpkg.New()
	record := &domain.StreamRecord{
		ID:         id,
		SessionID:  w.sessionID,
		StreamType: streamType,
		Sequence:   w.sequence,
		Content:    content,
		Redacted:   redacted,
		Timestamp:  time.Now(),
	}
	return w.store.CreateStreamRecord(ctx, record)
}

func (w *StreamWriter) appendRaw(content string) error {
	if w.rawFile == nil {
		if err := os.MkdirAll(filepath.Dir(w.rawPath), 0700); err != nil {
			return err
		}
		f, err := os.OpenFile(w.rawPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
		if err != nil {
			return err
		}
		w.rawFile = f
	}
	if _, err := w.rawFile.WriteString(content + "\n"); err != nil {
		return err
	}
	return nil
}

func (w *StreamWriter) WriteReader(ctx context.Context, streamType domain.StreamType, r io.Reader) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		if err := w.Write(ctx, streamType, scanner.Text()); err != nil {
			return fmt.Errorf("write stream record: %w", err)
		}
	}
	return scanner.Err()
}

// SplitProtocolStream separates protocol records (StreamTypeProtocol) from
// human-readable records (stdout/stderr/pty and other non-protocol streams).
func SplitProtocolStream(records []*domain.StreamRecord) (protocol []*domain.StreamRecord, human []*domain.StreamRecord) {
	for _, r := range records {
		if r == nil {
			continue
		}
		if r.StreamType == domain.StreamTypeProtocol {
			protocol = append(protocol, r)
		} else {
			human = append(human, r)
		}
	}
	return protocol, human
}
