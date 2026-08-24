package application

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

// Continuation implements `agents run --continue` (ADR-013): select the
// predecessor session, build an immutable HistoryBundle from its
// already-redacted logs, and expose the prompt element that carries the
// bounded context to the successor session.
//
// Delivery contract (ADR-013 §Decision A): the caller appends Result.Prompt
// as the FINAL argument of the composed command — identical exposure class to
// the plain request text, and immutably recorded in the execution snapshot.
// The bundle row itself is persisted only after the successor session exists;
// if the process crashes between launch and persistence, the snapshot argv
// retains the delivered bytes as evidence (documented ceiling).
//
// Selection order (ROADMAP Fast Run §6):
//  1. newest terminal session within the resolved project,
//  2. with Global, newest terminal session across all projects,
//  3. otherwise: actionable error.
//
// Plaintext secrets never enter bundles by construction: source logs are
// redacted before durable storage, and the bundle is built exclusively from
// those stored bytes.
type Continuation struct {
	store ports.Store
	ids   ports.IDGenerator
	clock ports.Clock

	readLogs      *ReadLogs
	listArtifacts *ListArtifacts
}

func NewContinuation(store ports.Store, ids ports.IDGenerator, clock ports.Clock, readLogs *ReadLogs, listArtifacts *ListArtifacts) *Continuation {
	return &Continuation{store: store, ids: ids, clock: clock, readLogs: readLogs, listArtifacts: listArtifacts}
}

type BuildContinuationInput struct {
	ProjectID   domain.ID
	Global      bool
	Actor       string
	RequestText string
	TailLimit   int // effective configured limit; clamped to domain bounds
}

type ContinuationResult struct {
	SourceSessionID domain.ID
	Prompt          string // final argv element: history block + request
	LogTailBytes    int
	ArtifactCount   int
	bundle          domain.HistoryBundle
}

// terminalStatus reports whether a session can serve as a continuation source.
func terminalStatus(s domain.SessionStatus) bool {
	switch s {
	case domain.SessionStatusSucceeded, domain.SessionStatusFailed,
		domain.SessionStatusTimedOut, domain.SessionStatusCanceled:
		return true
	default:
		return false
	}
}

func (uc *Continuation) pickSource(ctx context.Context, in BuildContinuationInput) (domain.Session, error) {
	candidates, err := uc.store.ListRecentSessions(ctx, in.ProjectID, 25)
	if err != nil {
		return domain.Session{}, err
	}
	if len(candidates) == 0 && in.Global && in.ProjectID != "" {
		if candidates, err = uc.store.ListRecentSessions(ctx, "", 50); err != nil {
			return domain.Session{}, err
		}
	}
	for _, s := range candidates {
		if !terminalStatus(s.Status) {
			continue
		}
		logs, err := uc.readLogs.Execute(ctx, s.ID, -1)
		if err != nil || len(logs) == 0 {
			continue // unreadable or empty logs are not compatible sources
		}
		return s, nil
	}
	return domain.Session{}, errors.New("continue: no terminal session with readable logs found; run a session first")
}

// BuildHistoryTail keeps the last tailLimit bytes of concatenated redacted
// logs, dropping a partial leading line so prompts start on a clean boundary.
// Exported because the delivery contract (final argv element) makes the exact
// tail construction part of the ADR-013 behavior surface.
func BuildHistoryTail(entries []domain.LogEntry, tailLimit int) string {
	limit := tailLimit
	if limit <= 0 {
		limit = domain.DefaultHistoryTailBytes
	}
	if limit > domain.MaxHistoryTailBytes {
		limit = domain.MaxHistoryTailBytes
	}
	var b strings.Builder
	for _, e := range entries {
		b.WriteString(e.Data)
		if !strings.HasSuffix(e.Data, "\n") {
			b.WriteString("\n")
		}
	}
	all := b.String()
	if len(all) > limit {
		cut := all[len(all)-limit:]
		if idx := strings.IndexByte(cut, '\n'); idx >= 0 && idx < len(cut)-1 {
			// Clean boundary exists inside the window; start after it.
			return cut[idx+1:]
		}
		// The window holds at most its own trailing newline; keep the raw cut
		// rather than returning an empty context.
		return cut
	}
	return all
}

// Build selects the source, materializes the bundle content and the prompt.
// It performs no writes; call Persist after the successor session exists.
func (uc *Continuation) Build(ctx context.Context, in BuildContinuationInput) (ContinuationResult, error) {
	source, err := uc.pickSource(ctx, in)
	if err != nil {
		return ContinuationResult{}, err
	}
	logs, err := uc.readLogs.Execute(ctx, source.ID, -1)
	if err != nil {
		return ContinuationResult{}, fmt.Errorf("continue: read source logs: %w", err)
	}
	tail := BuildHistoryTail(logs, in.TailLimit)
	if strings.TrimSpace(tail) == "" {
		return ContinuationResult{}, errors.New("continue: source session has no usable log content")
	}
	artifactCount := 0
	if artifacts, err := uc.listArtifacts.Execute(ctx, source.ID); err == nil {
		artifactCount = len(artifacts)
	}

	request := strings.TrimSpace(in.RequestText)
	if request == "" {
		request = "continue previous work"
	}
	prompt := fmt.Sprintf("[context from previous session %s]\n%s\n[end of previous session context]\n\n%s",
		string(source.ID), tail, request)

	rawID, err := uc.ids.New()
	if err != nil {
		return ContinuationResult{}, err
	}
	bundle := domain.HistoryBundle{
		ID:              domain.ID("hist_" + string(rawID)),
		ProjectID:       source.ProjectID,
		SourceSessionID: source.ID,
		RequestText:     request,
		LogTail:         tail,
		LogTailBytes:    len(tail),
		ArtifactCount:   artifactCount,
		CreatedAt:       uc.clock.Now(),
	}
	if err := domain.ValidateHistoryBundle(bundle); err != nil {
		return ContinuationResult{}, fmt.Errorf("continue: %w", err)
	}
	return ContinuationResult{
		SourceSessionID: source.ID,
		Prompt:          prompt,
		LogTailBytes:    len(tail),
		ArtifactCount:   artifactCount,
		bundle:          bundle,
	}, nil
}

// Persist links the bundle to the launched successor session and writes the
// immutable record. Call exactly once per successful launch.
func (uc *Continuation) Persist(ctx context.Context, res ContinuationResult, targetSessionID domain.ID) error {
	res.bundle.TargetSessionID = targetSessionID
	if strings.TrimSpace(string(res.bundle.TargetSessionID)) == "" {
		return errors.New("continue: persist: target session id is required")
	}
	if err := domain.ValidateHistoryBundle(res.bundle); err != nil {
		return fmt.Errorf("continue: persist: %w", err)
	}
	// Defense in depth: NUL-bearing content is rejected again here even if a
	// future caller bypasses Build.
	for _, s := range []string{res.bundle.RequestText, res.bundle.LogTail} {
		if strings.ContainsRune(s, '\x00') {
			return errors.New("continue: persist: bundle contains NUL")
		}
	}
	return uc.store.Atomic(ctx, func(tx ports.Tx) error {
		return tx.CreateHistoryBundle(ctx, res.bundle)
	})
}
