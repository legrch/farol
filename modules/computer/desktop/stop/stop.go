// Package stop is the Computer desktop adapter for the original Stop
// prerequisite: the read of the Stop ledger, which is how a restart learns that
// an original Stop is still pending. The Go drain alone admits, advances and
// refuses one; no request of the desktop can.
package stop

import (
	"context"

	connectorsvc "github.com/legrch/farol/modules/computer/app/services/connector"
	journal "github.com/legrch/farol/modules/computer/domain/journal"
	"github.com/legrch/farol/transport/desktop"
)

// Owner is the consumer-owned view of the original Stop owner; the adapter only
// decodes the request and shapes the outcome.
type Owner interface {
	Status(context.Context) (journal.StopLedger, error)
}

// Adapter serves the Stop method over one Owner.
type Adapter struct{ owner Owner }

// New serves the Stop method over owner. A nil owner has no Stop store behind
// it, so every well-formed request is refused as store-unavailable.
func New(owner Owner) *Adapter { return &Adapter{owner: owner} }

// ForOwner serves the Stop method over the concrete owner that boot holds,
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

// Methods exposes the Stop read. It is serialized.
func (a *Adapter) Methods() map[string]desktop.Method {
	return map[string]desktop.Method{
		"computer.stop.status": a.status(),
	}
}
