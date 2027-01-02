package delivery

import (
	"context"
	"errors"

	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// deliveryRecord is the settings owner as it keeps the one pending edit of its file.
type deliveryRecord interface {
	Read(context.Context, settings.Scope) *settingscap.Reading
	Replace(context.Context, settingscap.Replacing) *settingscap.Replaced
}

// Record is that record of one composition as the store of a delivery. That of an
// absent owner reads nothing and writes nothing.
func Record(owner *settingscap.Capability, scope settings.Scope) repoport.Deliveries {
	out := deliveries{Scope: scope}
	if owner != nil {
		out.Settings = owner
	}
	return out
}

// deliveries is the store Record answers.
type deliveries struct {
	Settings deliveryRecord
	Scope    settings.Scope
}

var _ repoport.Deliveries = deliveries{}

var errRecord = errors.New("settings_delivery_unavailable")

// LoadDelivery reads the record. Anything but a record read from what is current is an
// error, never an empty record.
func (s deliveries) LoadDelivery(ctx context.Context) (delivery.Snapshot, error) {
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
	snapshot := result.Snapshot
	snapshot.Folders = result.Folders
	return snapshot, nil
}

// SaveDelivery replaces the record over exactly the expected one. Only the
// owner's own word that nothing was written is NotWritten.
func (s deliveries) SaveDelivery(ctx context.Context, change delivery.Change) (delivery.Saved, error) {
	refused := delivery.Saved{Written: document.NotWritten}
	unknown := delivery.Saved{Written: document.Unknown}
	if s.Settings == nil || anothers(change.Next) || anothers(change.Expected.Pending) {
		return refused, nil
	}
	result := s.Settings.Replace(ctx, settingscap.Replacing{
		Scope:      s.Scope,
		Expected:   change.Expected,
		Next:       change.Next,
		Invalidate: change.InvalidateVerification,
	})
	switch {
	case result == nil:
		return unknown, errRecord
	case result.Written == document.NotWritten:
		return refused, nil
	case result.Written == document.Committed:
		readback := result.Snapshot
		return delivery.Saved{
			Written:  document.Committed,
			Readback: &readback,
		}, nil
	}
	return unknown, nil
}

// anothers reports a pending edit that this engine's journal does not hold.
func anothers(held *delivery.Pending) bool {
	return held != nil && held.Backend != delivery.Backend
}
