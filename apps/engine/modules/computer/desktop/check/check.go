// Package check is the Computer desktop adapter for the explicit connection
// check: the trusted host-pipe operations that claim, prepare, advance and
// observe one owner-clicked attempt. An explicit owner-clicked request is the
// sole source of the connection-check UUID. Every later phase is a separate RPC
// effect, while the original parent identity stays immutable. No RPC takes
// browser or native callbacks under the protected Go Store lock, and none ever
// Sends. Each action lives in its own file; this file only names the methods.
package check

import (
	"context"

	connectorsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/connector"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/transport/desktop"
)

// Owner is the consumer-owned view of the connection-check owner. The owner
// alone selects the original scope and sequences the short Go calls; the
// adapter only decodes the request and shapes the outcome.
type Owner interface {
	Claim(ctx context.Context, id, fingerprint string) (domain.Entry, bool, error)
	Prepare(ctx context.Context, id string, selected connectorsvc.ConnectionCheckSelection) (domain.Entry, string, error)
	Arm(ctx context.Context, id string) (domain.Entry, error)
	RetainSend(ctx context.Context, id string, knownSend bool) (domain.Entry, error)
	Confirm(ctx context.Context, id string) (domain.Entry, error)
	RefuseBeforeDispatch(ctx context.Context, id string) (domain.Entry, error)
	Observe(ctx context.Context, id string) (domain.Entry, error)
	ReceiptAvailable(ctx context.Context, id string) bool
}

// Adapter serves the four connection-check methods over one Owner.
type Adapter struct{ owner Owner }

// New serves the check methods over owner. A nil owner has no check store
// behind it, so every well-formed request is refused as store-unavailable.
func New(owner Owner) *Adapter { return &Adapter{owner: owner} }

// ForOwner serves the check methods over the concrete owner that boot holds,
// which is a nil pointer until composition assigns it. Storing a nil
// *ConnectionCheckOwner in the Owner interface would make the interface
// non-nil and send the request to a nil owner, so a nil pointer becomes a nil
// interface here and keeps the store-unavailable outcome.
func ForOwner(owner *connectorsvc.ConnectionCheckOwner) *Adapter {
	if owner == nil {
		return New(nil)
	}
	return New(owner)
}

// ready reports whether an owner stands behind the adapter.
func (a *Adapter) ready() bool { return a != nil && a.owner != nil }

// Methods exposes the four connection-check operations. They are serialized.
func (a *Adapter) Methods() map[string]desktop.Method {
	return map[string]desktop.Method{
		"computer.check.claim":   a.claim(),
		"computer.check.prepare": a.prepare(),
		"computer.check.advance": a.transition(),
		"computer.check.observe": a.observe(),
	}
}
