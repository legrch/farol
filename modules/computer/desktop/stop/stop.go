// Package stop is the Computer desktop adapter for the original Stop
// prerequisite: the explicit, trusted host-pipe operations that read the Stop
// ledger and admit, advance or refuse one original Stop. All effect decisions
// stay with the Go app owner and its protected existing Store. No renderer
// operation can manufacture a certificate or bypass a pending original Stop.
// Each action lives in its own file; this file only names the methods.
package stop

import (
	"context"

	connectorsvc "github.com/legrch/farol/modules/computer/app/services/connector"
	journal "github.com/legrch/farol/modules/computer/domain/journal"
	"github.com/legrch/farol/transport/desktop"
)

// Owner is the consumer-owned view of the original Stop owner. The owner alone
// qualifies the host provenance, the original Close acknowledgement and every
// phase; the adapter only decodes the request and shapes the outcome.
type Owner interface {
	Status(context.Context) (journal.StopLedger, error)
	Begin(context.Context, journal.StopRequest) (journal.StopEntry, bool, error)
	Advance(
		ctx context.Context, parentID string, phase journal.StopPhase,
		closure *journal.StopClosure, plan *journal.StopSettingsPlan,
		settings *journal.StopSettingsReceipt, cleanup *journal.StopCleanupReceipt,
	) (journal.StopEntry, error)
	RefuseBeforeStop(ctx context.Context, parentID string) error
}

// Adapter serves the four Stop methods over one Owner.
type Adapter struct{ owner Owner }

// New serves the Stop methods over owner. A nil owner has no Stop store behind
// it, so every well-formed request is refused as store-unavailable.
func New(owner Owner) *Adapter { return &Adapter{owner: owner} }

// ForOwner serves the Stop methods over the concrete owner that boot holds,
// which is a nil pointer until composition assigns it. Storing a nil
// *OriginalStopOwner in the Owner interface would make the interface non-nil
// and send the request to a nil owner, so a nil pointer becomes a nil
// interface here and keeps the store-unavailable outcome.
func ForOwner(owner *connectorsvc.OriginalStopOwner) *Adapter {
	if owner == nil {
		return New(nil)
	}
	return New(owner)
}

// ready reports whether an owner stands behind the adapter.
func (a *Adapter) ready() bool { return a != nil && a.owner != nil }

// Methods exposes the four Stop operations. They are serialized, and none
// takes browser or native callbacks under the protected Store lock.
func (a *Adapter) Methods() map[string]desktop.Method {
	return map[string]desktop.Method{
		"computer.stop.status":  a.status(),
		"computer.stop.admit":   a.admit(),
		"computer.stop.advance": a.transition(),
		"computer.stop.refuse":  a.refusal(),
	}
}
