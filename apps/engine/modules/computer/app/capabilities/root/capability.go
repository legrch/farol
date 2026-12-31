// Package root is the root that one connector session lives in: what a slot of
// it is made of, the order its parts are written, and what the session and its
// handlers ask of the root's claim set, journal and publications.
package root

import (
	"context"
	"time"

	connectorcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/execution"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/session"
	writecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/write"
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Parts are the parts of one slot the session never inspects: the host guard
// and concrete owner, the route with its socket methods M and built renewal
// scope, and the renewal scope once the slot started. The ports write each
// field once, in that order.
type Parts[M any] struct {
	Guard   *publication.Guard
	Owner   *connectorcap.Capability
	Route   *execution.Capability
	Methods M
	publication.Renewals
}

// Dependencies are what the root is made of. Journal, Clock, Edits and Sessions
// are read when used: composition may have them only later.
type Dependencies[M any] struct {
	Publications *publication.Capability
	// Lifetime is the backend lifetime.
	Lifetime context.Context
	Journal  func() repo.ConnectorJournal
	Clock    func() port.Clock
	// Claim consumes one ingress operation ID in the root's one claim set.
	Claim func(string) error
	// Edits is the root's writer of the edits as it is now.
	Edits func() writecap.Writer
	// Gate makes one new lock.
	Gate func() publication.Gate
	// Sessions is the session of the one slot, nil before it is composed.
	Sessions func() *session.Capability[*Parts[M]]
	// WithTimeout is context.WithTimeout, injected because this layer may not
	// reach it.
	WithTimeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)
}

// Capability is the root of the one connector session. A nil one was not
// composed: its slot ports have no root and it has no session to end.
type Capability[M any] struct {
	d Dependencies[M]
	// home answers the ports of the slots. New makes it once: ports compare it.
	home *session.SlotHome[*Parts[M]]
}

var _ capability.ConnectorVerifier[*Parts[struct{}]] = (*Capability[struct{}])(nil)

// New returns the root over its dependencies.
func New[M any](d Dependencies[M]) *Capability[M] {
	c := &Capability[M]{d: d}
	c.home = &session.SlotHome[*Parts[M]]{
		Composed: func() bool { return c.d.Publications != nil },
		Writes:   func() bool { return c.d.Edits().Serves() },
		Guarded:  func(p *Parts[M]) bool { return p.Guard != nil },
		Joins:    func(p *Parts[M]) bool { return p.Guard.Joins(c.d.Publications) },
		Routed:   func(p *Parts[M]) bool { return p.Route != nil },
		Issues:   func(p *Parts[M]) bool { return p.Route.Clock != nil },
		Sealed:   func(p *Parts[M]) authority.Approval { return p.Route.Sealed },
		Admit: func(ctx context.Context, p *Parts[M], kind authority.Capability) (capability.Execution, error) {
			return p.Route.Admit(ctx, kind)
		},
		Current: func(ctx context.Context, p *Parts[M], host connector.Host, inspect func(bool) error) error {
			return p.Guard.WithConnectorCurrent(ctx, host, inspect)
		},
	}
	return c
}
