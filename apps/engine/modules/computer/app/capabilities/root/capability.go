// Package root is the root that one connector session lives in: what a slot of
// it is made of, the order its parts are written, and what the session and its
// handlers ask of the root's claim set, journal and publications.
package root

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	connectorcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/connector"
	executioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/execution"
	publicationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/publication"
	sessioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/session"
	writecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/write"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Parts are the parts of one slot the session never inspects: the host guard
// and concrete owner, the route with its socket methods M and built renewal
// scope, and the renewal scope once the slot started. The ports write each
// field once, in that order.
type Parts[M any] struct {
	Guard   *publicationcap.Guard
	Owner   *connectorcap.Capability
	Route   *executioncap.Capability
	Methods M
	publicationcap.Renewals
}

// Deps are what the root is made of. Journal, Clock, Edits and Sessions
// are read when used: composition may have them only later.
type Deps[M any] struct {
	Publications capabilityport.Publications
	// Lifetime is the backend lifetime.
	Lifetime context.Context
	Journal  capabilityport.CommandsJournal
	Clock    clientport.RootClock
	// Claim consumes one ingress operation ID in the root's one claim set.
	Claim capabilityport.Operations
	// Edits is the root's writer of the edits as it is now.
	Edits capabilityport.Writer[writecap.Writer]
	// Gate makes one new lock.
	Gate capabilityport.LockFactory[capabilityport.PublicationLock]
	// Sessions is the session of the one slot, nil before it is composed.
	Sessions capabilityport.Slots[*sessioncap.Capability[*Parts[M]]]
	// Deadlines bounds shutdown with a backend timer.
	Deadlines clock.Deadlines
}

// Capability is the root of the one connector session. A nil one was not
// composed: its slot ports have no root and it has no session to end.
type Capability[M any] struct {
	d Deps[M]
	// home answers the ports of the slots. New makes it once: ports compare it.
	home *sessioncap.SlotHome[*Parts[M]]
}

var _ capabilityport.ConnectorVerifier[*Parts[struct{}]] = (*Capability[struct{}])(nil)

// New returns the root over its dependencies.
func New[M any](d Deps[M]) *Capability[M] {
	c := &Capability[M]{d: d}
	c.home = &sessioncap.SlotHome[*Parts[M]]{
		Composed: func() bool { return c.d.Publications != nil },
		Writes:   func() bool { return c.d.Edits.Writer().Serves() },
		Guarded:  func(p *Parts[M]) bool { return p.Guard != nil },
		Joins:    func(p *Parts[M]) bool { return p.Guard.Joins(c.d.Publications) },
		Routed:   func(p *Parts[M]) bool { return p.Route != nil },
		Issues:   func(p *Parts[M]) bool { return p.Route.Clock != nil },
		Sealed:   func(p *Parts[M]) authority.Approval { return p.Route.Sealed },
		Admit: func(ctx context.Context, p *Parts[M], kind authority.Capability) (capabilityport.Execution, error) {
			return p.Route.Admit(ctx, kind)
		},
		Current: func(ctx context.Context, p *Parts[M], host connector.Host, inspect func(bool) error) error {
			return p.Guard.WithConnectorCurrent(ctx, capabilityport.WithConnectorCurrentParams{
				Host:    host,
				Inspect: inspect,
			})
		},
	}
	return c
}
