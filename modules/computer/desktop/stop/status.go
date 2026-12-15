package stop

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	journal "github.com/legrch/farol/modules/computer/domain/journal"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/desktop"
)

type statusView struct {
	Present            bool    `json:"present"`
	Restricted         bool    `json:"restricted"`
	EntryCount         uint32  `json:"entryCount"`
	Delivery           string  `json:"delivery"`
	PendingOperationID *string `json:"pendingOperationId,omitempty"`
	PendingPhase       *string `json:"pendingPhase,omitempty"`
}

// status is the read of the Stop ledger. It carries no operation identity and
// reports at most one pending original Stop; a second pending entry is a
// ledger the Store must not hold, so it is unavailable, not guessed.
func (a *Adapter) status() desktop.Method {
	return desktop.Method{Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
		if r.OperationID != "" || ipc.ValidateJSON(r.Body) != nil ||
			wire.Validate("ComputerStopStatusRequest", r.Body) != nil {
			return desktop.InvalidRequest()
		}
		if !a.ready() {
			return nil, workspacect.StoreUnavailable()
		}
		ledger, err := a.owner.Status(ctx)
		if err != nil {
			return outcome(nil, err)
		}
		view := statusView{Present: len(ledger.Entries) != 0, Restricted: ledger.Pending(), EntryCount: uint32(len(ledger.Entries)), Delivery: "not_recorded"}
		for _, item := range ledger.Entries {
			if !item.Terminal() {
				if view.PendingOperationID != nil {
					return nil, workspacect.StoreUnavailable()
				}
				id, phase := item.Request.OperationID, string(item.Phase)
				if item.Phase == journal.StopUnresolved {
					phase = "unresolved"
				}
				view.PendingOperationID, view.PendingPhase = &id, &phase
			}
		}
		return desktop.Result(view, nil)
	}}
}
