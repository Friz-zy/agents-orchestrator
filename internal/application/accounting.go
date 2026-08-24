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

// EvaluateWithReservations includes open estimates so concurrent requests
// cannot collectively overshoot the cap (Phase 5.3 follow-up: atomic gate).
func (a *Accounting) EvaluateWithReservations(ctx context.Context, principal string,
	budgetNano int64) (BudgetState, error) {

	spent, err := a.store.SpentNano(ctx, principal)
	if err != nil {
		return BudgetState{}, fmt.Errorf("accounting: %w", err)
	}
	reserved, err := a.store.ReservedNano(ctx, principal)
	if err != nil {
		return BudgetState{}, fmt.Errorf("accounting: %w", err)
	}
	state := BudgetState{SpentNano: spent + reserved, BudgetNano: budgetNano}
	if budgetNano > 0 && state.SpentNano >= budgetNano {
		state.Exhausted = true
	}
	return state, nil
}

// Reserve opens an estimate for correlation inside one transaction that also
// re-evaluates the budget: single-node SQLite write serialization makes the
// check-and-insert atomic.
func (a *Accounting) Reserve(ctx context.Context, correlationID, principal string,
	budgetNano, estimateNano int64) error {

	return a.store.Atomic(ctx, func(tx ports.Tx) error {
		if budgetNano > 0 {
			spent, err := tx.SpentNano(ctx, principal)
			if err != nil {
				return err
			}
			reserved, err := tx.ReservedNano(ctx, principal)
			if err != nil {
				return err
			}
			if spent+reserved+estimateNano > budgetNano {
				te, terr := domain.NewProxyTerminalError(domain.ProxyErrBudgetExhausted,
					"client spend budget exhausted", correlationID)
				if terr != nil {
					return terr
				}
				return te
			}
		}
		return tx.CreateBudgetReservation(ctx, correlationID, principal, estimateNano, a.clock.Now())
	})
}

// Confirm releases the reservation after actual usage has been recorded; the
// usage row carries the authoritative cost going forward.
func (a *Accounting) Confirm(ctx context.Context, correlationID string) error {
	return a.store.Atomic(ctx, func(tx ports.Tx) error {
		return tx.DeleteBudgetReservation(ctx, correlationID)
	})
}

// Record persists one attempt's accounting row. Errors from upstreams that
// never produced tokens still record as failed attempts with zero tokens —
// the audit trail keeps the richer narrative.
func (a *Accounting) Record(ctx context.Context, rec domain.ProxyUsageRecord) error {
	return a.store.Atomic(ctx, func(tx ports.Tx) error {
		return tx.RecordProxyUsage(ctx, rec, a.clock.Now())
	})
}
