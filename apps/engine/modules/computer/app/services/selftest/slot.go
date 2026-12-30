package selftest

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/selftest"
)

// Slot is the self-test operations of the one connector slot a request was
// selected on. Each is read when the request reaches it.
type Slot struct {
	// Markers and History list the workspace's self-test markers and
	// durable parents under the slot's read lease.
	Markers func(ctx context.Context, workspace string) ([]selftest.MarkerHistoryEntry, error)
	History func(ctx context.Context, workspace string) ([]selftest.HistoryEntry, error)
	// Select retains the original durable parent of operation; Reserved
	// returns only the parent this process's original selection retained.
	Select   func(ctx context.Context, workspace, operation string, publication wire.Publication) (*Execution, error)
	Reserved func(workspace, operation string, publication wire.Publication) (*Execution, error)
	// Observe reads the durable parent of binding.
	Observe func(ctx context.Context, binding mutation.SelfTestBinding) (selftest.Report, error)
	// MarkerRepository is the store's marker repository, nil without a
	// ledger owner.
	MarkerRepository func() repo.SelfTestMarkerRepository
	// Owner is the root's identity an observed selection is bound to.
	Owner func() Owner
}

// Operations is the slot's self-test operations for the desktop methods.
func (c Connector) Operations() *Slot {
	return &Slot{Markers: c.Markers, History: c.History, Select: c.Select, Reserved: c.Reserved, Observe: c.Observe,
		MarkerRepository: func() repo.SelfTestMarkerRepository { return c.scratch().Repository },
		Owner: func() Owner {
			if c.Identity == nil {
				return Owner{}
			}
			return c.Identity()
		},
	}
}

// Selection selects, for each request, the operations of the slot that is
// current then. A slot is an S, and over is the self-test over one.
func Selection[S any](current func(context.Context) (S, error), over func(S) Connector) func(context.Context) (*Slot, error) {
	return func(ctx context.Context) (*Slot, error) {
		slot, err := current(ctx)
		if err != nil {
			return nil, err
		}
		return over(slot).Operations(), nil
	}
}
