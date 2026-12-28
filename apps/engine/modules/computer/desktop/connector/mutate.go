package connector

import (
	"context"
	"sync"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/pkg/envelope"
)

// Records is the root's composed mutation owner: the connector's recovery
// ledger and the ledger views its operations use.
type Records interface {
	repo.ConnectorLedger
	Mutations() (repo.Ledger[*mutationsvc.Attempt], error)
	Processes() (repo.Ledger[*processsvc.Attempt], error)
}

// Writer is that owner as it is now. The zero value is a composition without
// one.
type Writer struct {
	Records Records
	// Joined reports that the owner serves this connector's root.
	Joined     bool
	Repository repo.MutationRepository
	Native     store.MutableWorkspace
	Digester   client.MutationDigester
}

// WriterOf is a mutation owner as the composing root reads it: its records,
// whether it serves that root, and its write owners. The zero records stay
// absent, so that every operation refuses them.
func WriterOf[R interface {
	comparable
	Records
}](records R, joined bool, writes capability.MutationOwners) Writer {
	var none R
	if records == none {
		return Writer{}
	}
	return Writer{Records: records, Joined: joined, Repository: writes.Repository, Native: writes.Native, Digester: writes.Digester}
}

func (c *Connector) writer() Writer {
	if c == nil || c.Writer == nil {
		return Writer{}
	}
	return c.Writer()
}

// MutationConnector is the connector mutation operations over the root's
// current state.
func (c *Connector) MutationConnector() *mutationsvc.Connector {
	return mutationsvc.NewConnector(c.mutationDependencies())
}

// mutationDependencies reads the root's current state. Without this root's
// ledger the operations refuse.
func (c *Connector) mutationDependencies() mutationsvc.ConnectorDependencies {
	d := mutationsvc.ConnectorDependencies{Valid: envelope.ValidID, Unavailable: workspacect.StoreUnavailable}
	if c == nil || c.Identify == nil {
		return d
	}
	id := c.Identify()
	d.OwnerID, d.ComputerID, d.ProfileID, d.Clock = id.OwnerID, id.ComputerID, id.ProfileID, c.Clock
	w := c.writer()
	if w.Records == nil || !w.Joined {
		return d
	}
	view, err := w.Records.Mutations()
	if err != nil {
		return d
	}
	d.Ledger, d.Gate = view, func() mutationsvc.Gate { return &sync.Mutex{} }
	d.Repository, d.Native, d.Digester = w.Repository, w.Native, w.Digester
	return d
}

// CheckMutationSlot confirms that the socket's previously selected slot is
// still the exact live connector incarnation: a current request selects neither
// an owner nor a write lease. The session service compares it under its
// admission and releases it before repository or native IO. The original
// execution/read lease rechecks authority at the existing effect/disclosure
// gates.
func (c *Connector) CheckMutationSlot(ctx context.Context, slot *Slot, current domain.Execution) error {
	var named session.SlotHandle // stays nil for a nil slot; a typed nil is not nil
	if slot != nil {
		named = slot
	}
	_, err := c.Service.ConfirmMutationSlot(ctx, session.ConfirmMutationSlotQuery{Slot: named, Execution: current})
	return err
}
