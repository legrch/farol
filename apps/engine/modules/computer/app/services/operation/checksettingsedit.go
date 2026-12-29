package operation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// CheckSettingsEditQuery asks for the early Settings check.
type CheckSettingsEditQuery struct{}

// CheckSettingsEditResult is the early check's refusal; Admitted passes.
type CheckSettingsEditResult struct {
	Refusal ledger.Refusal
}

// CheckSettingsEdit refuses an edit before it waits on the approval refresh
// a recovery Open may hold. It is only a fast refusal: AdmitSettingsEdit
// decides again.
func (l *Ledger[P]) CheckSettingsEdit(_ context.Context, _ CheckSettingsEditQuery) (*CheckSettingsEditResult, error) {
	l.gate.Lock()
	defer l.gate.Unlock()
	return &CheckSettingsEditResult{Refusal: ledger.CheckSettings(l.state, l.scratchPending())}, nil
}
