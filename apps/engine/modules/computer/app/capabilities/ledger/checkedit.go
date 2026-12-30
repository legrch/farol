package ledger

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// CheckEdit, AdmitEdit, ReadEdit and SettleEdit are repo.SettingsLedger.
func (r *Capability[M, P, S]) CheckEdit(ctx context.Context) (ledger.Refusal, error) {
	// A failed check or admission never reads as Admitted, the zero Refusal.
	out, err := r.ledger.checkSettingsEdit(ctx, checkSettingsEditQuery{})
	if err != nil {
		return ledger.Frozen, err
	}
	return out.Refusal, nil
}

// checkSettingsEditQuery asks for the early Settings check.
type checkSettingsEditQuery struct{}

// checkSettingsEditResult is the early check's refusal; Admitted passes.
type checkSettingsEditResult struct {
	Refusal ledger.Refusal
}

// checkSettingsEdit refuses an edit before it waits on the approval refresh
// a recovery Open may hold. It is only a fast refusal: admitSettingsEdit
// decides again.
func (l *book[P]) checkSettingsEdit(_ context.Context, _ checkSettingsEditQuery) (*checkSettingsEditResult, error) {
	l.gate.Lock()
	defer l.gate.Unlock()
	return &checkSettingsEditResult{Refusal: ledger.CheckSettings(l.state, l.scratchPending())}, nil
}
