// Package continuity is the Computer desktop adapter for the continuity-status
// read: the explicit, trusted host-pipe operation that reports the protected
// original WAL as diagnostic custody. It never creates authority.
package continuity

import (
	"context"

	continuitysvc "github.com/legrch/farol/modules/computer/app/services/continuity"
	"github.com/legrch/farol/transport/desktop"
)

// Owner is the consumer-owned view of the continuity service.
type Owner interface {
	Status(context.Context, continuitysvc.StatusQuery) (*continuitysvc.StatusResult, error)
}

// Adapter serves the continuity-status method over one Owner.
type Adapter struct{ owner Owner }

// New serves the method over owner. A nil owner has no custody behind it, so
// every well-formed request is refused as store-unavailable.
func New(owner Owner) *Adapter { return &Adapter{owner: owner} }

// ForOwner serves the method over the concrete service that boot holds, which
// may be a nil pointer. A nil pointer becomes a nil interface so the request
// keeps the store-unavailable outcome instead of reaching a nil service.
func ForOwner(owner *continuitysvc.Service) *Adapter {
	if owner == nil {
		return New(nil)
	}
	return New(owner)
}

// ready reports whether an owner stands behind the adapter.
func (a *Adapter) ready() bool { return a != nil && a.owner != nil }

// Methods exposes the continuity-status operation. It is serialized.
func (a *Adapter) Methods() map[string]desktop.Method {
	return map[string]desktop.Method{
		"computer.continuity.status": a.status(),
	}
}
