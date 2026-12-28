package settings

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// slotRecord is the settings owner as it keeps the one pending edit of its file.
type slotRecord interface {
	Read(context.Context, ReadQuery) (*ReadResult, error)
	Replace(context.Context, ReplaceCommand) (*ReplaceResult, error)
}

// Deliveries is that record of one composition as the store of a delivery.
type Deliveries struct {
	Settings slotRecord
	Scope    settings.Scope
}

var _ repo.DeliveryStore = Deliveries{}

// backend is the only journal the record can name.
const backend = "go-owner-v2"

var errRecord = errors.New("settings_delivery_unavailable")

// Load reads the record. Anything but a record read from what is current is an
// error, never an empty record.
func (s Deliveries) Load(ctx context.Context) (delivery.Snapshot, error) {
	if s.Settings == nil {
		return delivery.Snapshot{}, errRecord
	}
	result, err := s.Settings.Read(ctx, ReadQuery{Scope: s.Scope})
	switch {
	case err != nil:
		return delivery.Snapshot{}, err
	case result == nil || result.Status != "ok":
		// A read cut off by its caller says nothing about the file.
		if ctx.Err() != nil {
			return delivery.Snapshot{}, ctx.Err()
		}
		return delivery.Snapshot{}, errRecord
	}
	snapshot := loaded(result.Slot)
	snapshot.Folders = result.Folders
	return snapshot, nil
}

// CompareAndSet replaces the record over exactly the expected one. Only the
// owner's own word that nothing was written is NotWritten.
func (s Deliveries) CompareAndSet(ctx context.Context, change delivery.Change) (delivery.Saved, error) {
	refused := delivery.Saved{Publication: delivery.NotWritten}
	unknown := delivery.Saved{Publication: delivery.Unknown}
	next, ours := stored(change.Next)
	before, known := stored(change.Expected.Pending)
	if s.Settings == nil || !ours || !known {
		return refused, nil
	}
	current := change.Expected.Current
	result, err := s.Settings.Replace(ctx, ReplaceCommand{Scope: s.Scope, Next: next, Invalidate: change.InvalidateVerification,
		Expected: settings.Slot{Revision: change.Expected.Revision, ProfileID: current.ProfileID, OwnerID: current.OwnerID,
			ComputerID: current.ComputerID, Generation: current.Generation, Pending: before,
			Invalidated: change.Expected.VerificationInvalidated, Checked: change.Expected.Checked}})
	switch {
	case err != nil || result == nil:
		return unknown, err
	case result.Publication == settings.DocumentNotWritten:
		return refused, nil
	case result.Publication == settings.DocumentCommitted:
		readback := loaded(result.Slot)
		return delivery.Saved{Publication: delivery.Committed, Readback: &readback}, nil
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
