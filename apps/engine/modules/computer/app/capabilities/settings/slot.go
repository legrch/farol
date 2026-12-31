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
	Read(context.Context, settings.Scope) *Reading
	Replace(context.Context, Replacing) *Replaced
}

// Slot is that record of one composition as the store of a delivery. That of an
// absent owner reads nothing and writes nothing.
func (s *Capability) Slot(scope settings.Scope) repo.DeliveryStore {
	out := deliveries{Scope: scope}
	if s != nil {
		out.Settings = s
	}
	return out
}

// deliveries is the store Slot answers.
type deliveries struct {
	Settings slotRecord
	Scope    settings.Scope
}

var _ repo.DeliveryStore = deliveries{}

var errRecord = errors.New("settings_delivery_unavailable")

// Load reads the record. Anything but a record read from what is current is an
// error, never an empty record.
func (s deliveries) Load(ctx context.Context) (delivery.Snapshot, error) {
	if s.Settings == nil {
		return delivery.Snapshot{}, errRecord
	}
	result := s.Settings.Read(ctx, s.Scope)
	switch {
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
func (s deliveries) CompareAndSet(ctx context.Context, change delivery.Change) (delivery.Saved, error) {
	refused := delivery.Saved{Publication: delivery.NotWritten}
	unknown := delivery.Saved{Publication: delivery.Unknown}
	next, ours := journalSlot.Stored(change.Next)
	before, known := journalSlot.Stored(change.Expected.Pending)
	if s.Settings == nil || !ours || !known {
		return refused, nil
	}
	current := change.Expected.Current
	result := s.Settings.Replace(ctx, Replacing{Scope: s.Scope, Next: next, Invalidate: change.InvalidateVerification,
		Expected: settings.Slot{Revision: change.Expected.Revision, ProfileID: current.ProfileID, OwnerID: current.OwnerID,
			ComputerID: current.ComputerID, Generation: current.Generation, Pending: before,
			Invalidated: change.Expected.VerificationInvalidated, Checked: change.Expected.Checked}})
	switch {
	case result == nil:
		return unknown, errRecord
	case result.Publication == settings.DocumentNotWritten:
		return refused, nil
	case result.Publication == settings.DocumentCommitted:
		readback := journalSlot.Loaded(result.Slot)
		return delivery.Saved{Publication: delivery.Committed, Readback: &readback}, nil
	}
	return unknown, nil
}
