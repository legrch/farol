package settings

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	journalSlot "github.com/legrch/farol/apps/engine/modules/computer/domain/slot"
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
	snapshot := journalSlot.Loaded(result.Slot)
	snapshot.Folders = result.Folders
	return snapshot, nil
}

// CompareAndSet replaces the record over exactly the expected one. Only the
// owner's own word that nothing was written is NotWritten.
func (s Deliveries) CompareAndSet(ctx context.Context, change delivery.Change) (delivery.Saved, error) {
	refused := delivery.Saved{Publication: delivery.NotWritten}
	unknown := delivery.Saved{Publication: delivery.Unknown}
	next, ours := journalSlot.Stored(change.Next)
	before, known := journalSlot.Stored(change.Expected.Pending)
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
		readback := journalSlot.Loaded(result.Slot)
		return delivery.Saved{Publication: delivery.Committed, Readback: &readback}, nil
	}
	return unknown, nil
}
