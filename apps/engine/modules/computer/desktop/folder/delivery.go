package folder

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/delivery"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Record is the settings owner as it keeps the one pending edit of its file.
type Record interface {
	Read(context.Context, app.ReadQuery) (*app.ReadResult, error)
	Replace(context.Context, app.ReplaceCommand) (*app.ReplaceResult, error)
}

// Slots is that record of one composition as the delivery owner's store.
type Slots struct {
	Settings Record
	Scope    settings.Scope
}

var _ delivery.Store = Slots{}

// backend is the only journal the record can name.
const backend = "go-owner-v2"

// Load reads the record. Anything but a record read from what is current is an
// error, never an empty record.
func (s Slots) Load(ctx context.Context) (delivery.Snapshot, error) {
	if s.Settings == nil {
		return delivery.Snapshot{}, absent
	}
	result, err := s.Settings.Read(ctx, app.ReadQuery{Scope: s.Scope})
	switch {
	case err != nil:
		return delivery.Snapshot{}, err
	case result == nil || result.Status != "ok":
		// A read cut off by its caller says nothing about the file.
		if ctx.Err() != nil {
			return delivery.Snapshot{}, ctx.Err()
		}
		return delivery.Snapshot{}, absent
	}
	snapshot := loaded(result.Slot)
	snapshot.Folders = result.Folders
	return snapshot, nil
}

// CompareAndSet replaces the record over exactly the expected one. Only the
// owner's own word that nothing was written is NotWritten.
func (s Slots) CompareAndSet(ctx context.Context, change delivery.Change) (delivery.SaveResult, error) {
	refused := delivery.SaveResult{Publication: delivery.NotWritten}
	unknown := delivery.SaveResult{Publication: delivery.PublicationUnknown}
	next, ours := stored(change.Next)
	before, known := stored(change.Expected.Pending)
	if s.Settings == nil || !ours || !known {
		return refused, nil
	}
	current := change.Expected.Current
	result, err := s.Settings.Replace(ctx, app.ReplaceCommand{Scope: s.Scope, Next: next, Invalidate: change.InvalidateVerification,
		Expected: settings.Slot{Revision: change.Expected.Revision, ProfileID: current.ProfileID, OwnerID: current.OwnerID,
			ComputerID: current.ComputerID, Generation: current.Generation, Pending: before,
			Invalidated: change.Expected.VerificationInvalidated, Checked: change.Expected.Checked}})
	switch {
	case err != nil || result == nil:
		return unknown, err
	case result.Publication == repo.DocumentNotWritten:
		return refused, nil
	case result.Publication == repo.DocumentCommitted:
		readback := loaded(result.Slot)
		return delivery.SaveResult{Publication: delivery.Committed, Readback: &readback}, nil
	}
	return unknown, nil
}

// stored is a pending edit as the record holds it; false for one of another
// journal.
func stored(held *delivery.Pending) (*settings.Pending, bool) {
	if held == nil {
		return nil, true
	}
	return &settings.Pending{OperationID: held.OperationID, ProfileID: held.ProfileID, WorkspaceID: held.WorkspaceID,
		RelativePath: held.RelativePath, ComputerGeneration: held.ComputerGeneration, BeforeSHA256: held.BeforeSHA256,
		SubmittedAt: held.SubmittedAt}, held.Backend == backend
}

func loaded(slot settings.Slot) delivery.Snapshot {
	snapshot := delivery.Snapshot{Revision: slot.Revision, VerificationInvalidated: slot.Invalidated, Checked: slot.Checked,
		Current: delivery.Identity{ProfileID: slot.ProfileID, OwnerID: slot.OwnerID, ComputerID: slot.ComputerID, Generation: slot.Generation}}
	if held := slot.Pending; held != nil {
		snapshot.Pending = &delivery.Pending{Backend: backend, OperationID: held.OperationID, ProfileID: held.ProfileID,
			WorkspaceID: held.WorkspaceID, RelativePath: held.RelativePath, ComputerGeneration: held.ComputerGeneration,
			BeforeSHA256: held.BeforeSHA256, SubmittedAt: held.SubmittedAt}
	}
	return snapshot
}

// Mutations is the sole mutation owner of a launch, which composes the delivery
// of its edits over a store.
type Mutations interface {
	Delivery(delivery.Store) (*delivery.Delivery, error)
}

// NewEdits composes the edit of the folder commands: the mutation owner's
// delivery over the settings record, dispatched under the published approval.
// Each call makes a delivery with its own fences, so a launch composes the one
// for its mutation owner and no other.
func NewEdits(mutations Mutations, slots Slots, published Published) (Edits, error) {
	if mutations == nil || slots.Settings == nil || published.Root == nil {
		return Edits{}, absent
	}
	composed, err := mutations.Delivery(slots)
	if err != nil {
		return Edits{}, err
	}
	return Edits{Delivery: composed, Publication: published.Publication}, nil
}

// EditsOf is NewEdits for a launch whose mutation owner is optional. Without one
// there is no edit, and the commands refuse it before anything is saved.
func EditsOf[M interface {
	comparable
	Mutations
}](mutations M, slots Slots, published Published) (Edits, error) {
	var none M
	if mutations == none {
		return Edits{}, nil
	}
	return NewEdits(mutations, slots, published)
}
