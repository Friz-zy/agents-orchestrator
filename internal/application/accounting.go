package application

import (
	"context"
	"fmt"

	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

// Accounting implements Phase 5.3 budgets and durable usage records on top of
// SQLite.
//
// Known ceiling (documented, deliberate): cost pricing catalogs are not part
// of this slice, so recorded attempts carry zero cost until a price source
// lands. The budget check is therefore a cumulative-spend gate evaluated
// before dispatch; two concurrent first requests can both pass the gate
// because there is no meaningful per-request estimate to reserve yet. When
// pricing arrives, reservation rows must be introduced before this becomes
// multi-tenant.
type Accounting struct {
	store ports.Store
	clock ports.Clock
}

func NewAccounting(store ports.Store, clock ports.Clock) *Accounting {
	return &Accounting{store: store, clock: clock}
}

// BudgetState reports the principal's spend against its cap.
type BudgetState struct {
	SpentNano  int64
	BudgetNano int64 // 0 = unlimited
	Exhausted  bool
}

func (a *Accounting) Evaluate(ctx context.Context, principal string, budgetNano int64) (BudgetState, error) {
	spent, err := a.store.SpentNano(ctx, principal)
	if err != nil {
		return BudgetState{}, fmt.Errorf("accounting: %w", err)
	}
	state := BudgetState{SpentNano: spent, BudgetNano: budgetNano}
	if budgetNano > 0 && spent >= budgetNano {
		state.Exhausted = true
	}
	return state, nil
}

// Record persists one attempt's accounting row. Errors from upstreams that
// never produced tokens still record as failed attempts with zero tokens —
// the audit trail keeps the richer narrative.
func (a *Accounting) Record(ctx context.Context, rec domain.ProxyUsageRecord) error {
	return a.store.Atomic(ctx, func(tx ports.Tx) error {
		return tx.RecordProxyUsage(ctx, rec, a.clock.Now())
	})
}
