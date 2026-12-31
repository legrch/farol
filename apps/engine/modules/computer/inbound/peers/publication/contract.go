// Package publication publishes the current publication of one Computer root:
// what a neighbor may check under the root's gates, and whom that root serves.
// It grants nothing and reads no Store.
package publication

import (
	"context"
	"errors"
	"time"

	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
)

// ErrUnavailable reports that no completed inspection was made.
var ErrUnavailable = errors.New("publication: unavailable")

// Identity is the backend context and owner a root was built for.
type Identity struct {
	ProfileID, BackendGeneration, OwnerID string
}

// Current is the root's state during one inspection: the fence, the root's
// uncertainty and the publication the root holds.
type Current struct {
	Unknown, Exhausted, Active bool
	// Withdrawing is a withdrawal under way, which waits for an admission: the
	// publication is no longer current, though its fence still stands.
	Withdrawing bool
	// Published reports a publication; Fence is the fence it was published at
	// and Revision the one held now.
	Published bool
	Fence     string
	Revision  uint64
	// Carried is what the publisher attached to the publication, nil without
	// one. It is shared and never changed after Publish.
	Carried any
	// ExpiresAt is when the latest acknowledged approval of the publication
	// ends, the renewed one where there is one. Zero without a publication.
	ExpiresAt time.Time
}

// owner is the root's publication state.
type owner interface {
	WithCurrent(context.Context, func(rules.Current) error) error
	Identity(context.Context, app.IdentityQuery) (*app.IdentityResult, error)
}

// Contract is one root's publication. A root has one for its whole life, so
// its pointer names the root.
type Contract struct{ owner owner }

func New(service owner) *Contract { return &Contract{service} }

// Identity is whom the root serves, asked of the root each time. An absent
// owner serves nobody.
func (c *Contract) Identity(ctx context.Context) (Identity, bool) {
	if c == nil || c.owner == nil {
		return Identity{}, false
	}
	out, err := c.owner.Identity(ctx, app.IdentityQuery{})
	if err != nil {
		return Identity{}, false
	}
	return Identity{ProfileID: out.Identity.ProfileID, BackendGeneration: out.Identity.BackendGeneration, OwnerID: out.Identity.OwnerID}, true
}

// WithCurrent runs inspect under the root's fence and state gates, so a
// withdrawal, a poison and a republication wait for it. inspect performs no IO
// and takes no root gate; its own refusal is returned unchanged.
func (c *Contract) WithCurrent(ctx context.Context, inspect func(Current) error) error {
	if c == nil || c.owner == nil || inspect == nil {
		return ErrUnavailable
	}
	calls := 0
	var inspected error
	err := c.owner.WithCurrent(ctx, func(held rules.Current) error {
		if calls++; calls != 1 {
			return ErrUnavailable
		}
		fence, published := held.Known.Fence()
		inspected = inspect(Current{Unknown: held.Unknown, Exhausted: held.Exhausted, Active: held.Active, Withdrawing: held.Withdrawing,
			Published: published, Fence: fence, Revision: held.Revision, Carried: held.Known.Carried(),
			ExpiresAt: held.Known.Expiry()})
		return inspected
	})
	if err == nil {
		// Success is one completed inspection that the consumer accepted,
		// whatever the owner made of its answer.
		if calls != 1 {
			return ErrUnavailable
		}
		return inspected
	}
	if inspected != nil && errors.Is(err, inspected) {
		return inspected
	}
	return ErrUnavailable
}

type reader interface {
	Held(context.Context, app.HeldQuery) (*app.HeldResult, error)
}

// Carried reads the Task selection while the caller holds the state gate.
// An unavailable read carries no selection.
func Carried(owner reader) any {
	held, err := owner.Held(context.Background(), app.HeldQuery{State: true, Known: true})
	if err != nil {
		return nil
	}
	return held.Known.Carried()
}
