package policy

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/modules/computer/app/ports/repo"
	"github.com/legrch/farol/modules/computer/app/services/delivery"
	service "github.com/legrch/farol/modules/computer/app/services/settings"
	"github.com/legrch/farol/modules/computer/domain/settings"
)

// Pending edit delivery keeps its correlation in one slot of the document and
// reads and replaces it over the one writer, in process.

// SlotOwner is the writer's side of that slot.
type SlotOwner interface {
	Read(context.Context, service.ReadQuery) (*service.ReadResult, error)
	Replace(context.Context, service.ReplaceCommand) (*service.ReplaceResult, error)
}

// Slots is delivery's store over the writer.
type Slots struct {
	Owner SlotOwner
	Scope settings.Scope
}

var _ delivery.Store = Slots{}

// ownerBackend is the one journal shape delivery writes.
const ownerBackend = "go-owner-v2"

// storeLimit is how long one reading or replacement may take, as it was for the
// exchange with the desktop.
const storeLimit = 14 * time.Second

var errSlot = errors.New("settings_delivery_slot_unavailable")

// Load reads the slot. A file that moved on, a lost writer and an
// unrepresentable record are errors, never an empty slot.
func (s Slots) Load(ctx context.Context) (delivery.Snapshot, error) {
	ctx, done := context.WithTimeout(ctx, storeLimit)
	defer done()
	read, err := s.Owner.Read(ctx, service.ReadQuery{Scope: s.Scope})
	if err != nil || read.Status != "ok" {
		return delivery.Snapshot{}, errSlot
	}
	return slotted(read.Slot), nil
}

// CompareAndSet replaces the slot over exactly the expected one.
func (s Slots) CompareAndSet(ctx context.Context, change delivery.Change) (delivery.SaveResult, error) {
	ctx, done := context.WithTimeout(ctx, storeLimit)
	defer done()
	unknown := delivery.SaveResult{Publication: delivery.PublicationUnknown}
	next := change.Next
	if next != nil && next.Backend != ownerBackend {
		return delivery.SaveResult{Publication: delivery.NotWritten}, nil
	}
	expected := settings.Slot{Revision: change.Expected.Revision, ProfileID: change.Expected.Current.ProfileID,
		OwnerID: change.Expected.Current.OwnerID, ComputerID: change.Expected.Current.ComputerID,
		Generation: change.Expected.Current.Generation, Pending: pending(change.Expected.Pending),
		Invalidated: change.Expected.VerificationInvalidated}
	replaced, err := s.Owner.Replace(ctx, service.ReplaceCommand{Scope: s.Scope, Expected: expected, Next: pending(next),
		Invalidate: change.InvalidateVerification})
	if err != nil {
		return unknown, err
	}
	switch replaced.Publication {
	case repo.DocumentNotWritten:
		return delivery.SaveResult{Publication: delivery.NotWritten}, nil
	case repo.DocumentCommitted:
		readback := slotted(replaced.Slot)
		return delivery.SaveResult{Publication: delivery.Committed, Readback: &readback}, nil
	}
	return unknown, nil
}

func pending(p *delivery.Pending) *settings.Pending {
	if p == nil {
		return nil
	}
	return &settings.Pending{OperationID: p.OperationID, ProfileID: p.ProfileID, WorkspaceID: p.WorkspaceID,
		RelativePath: p.RelativePath, ComputerGeneration: p.ComputerGeneration, BeforeSHA256: p.BeforeSHA256, SubmittedAt: p.SubmittedAt}
}

func slotted(s settings.Slot) delivery.Snapshot {
	out := delivery.Snapshot{Revision: s.Revision, VerificationInvalidated: s.Invalidated,
		Current: delivery.Identity{ProfileID: s.ProfileID, OwnerID: s.OwnerID, ComputerID: s.ComputerID, Generation: s.Generation}}
	if p := s.Pending; p != nil {
		out.Pending = &delivery.Pending{Backend: ownerBackend, OperationID: p.OperationID, ProfileID: p.ProfileID,
			WorkspaceID: p.WorkspaceID, RelativePath: p.RelativePath, ComputerGeneration: p.ComputerGeneration,
			BeforeSHA256: p.BeforeSHA256, SubmittedAt: p.SubmittedAt}
	}
	return out
}
