// Package computerfixture adapts test probes to Computer ports.
package computerfixture

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	commandcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/command"
	publicationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/publication"
	writecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/write"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

type Identity func() authority.PublicationIdentity

func (f Identity) PublicationIdentity() authority.PublicationIdentity {
	return f()
}

type Connector func() clientport.ConnectorIdentity

func (f Connector) Identity() clientport.ConnectorIdentity {
	return f()
}

type Clock func() clock.Clock

func (f Clock) CurrentClock() clock.Clock {
	return f()
}

type Gate func() gate.Gate

func (f Gate) NewGate() gate.Gate {
	return f()
}

type Refresh func(ctx context.Context) error

func (f Refresh) Refresh(ctx context.Context) error {
	return f(ctx)
}

type Approval func(ctx context.Context, p identity.Publication) (capabilityport.CurrentOwnerApproval, error)

func (f Approval) Approval(ctx context.Context, p identity.Publication) (capabilityport.CurrentOwnerApproval, error) {
	return f(ctx, p)
}

type Lease func(ctx context.Context, p identity.Publication) (capabilityport.CurrentOwnerApproval, error)

func (f Lease) Lease(ctx context.Context, p identity.Publication) (capabilityport.CurrentOwnerApproval, error) {
	return f(ctx, p)
}

type Native func() bool

func (f Native) HasNative() bool {
	return f()
}

type Folders func() clientport.Folders

func (f Folders) NativeFolders() clientport.Folders {
	return f()
}

type Revoked func() bool

func (f Revoked) Unknown() bool {
	return f()
}

type Consume func(id string) error

func (f Consume) Consume(id string) error {
	return f(id)
}

type Cancel func()

func (f Cancel) CancelLifetime() {
	f()
}

type Route func() (capabilityport.ReadRoute, error)

func (f Route) Selected() (capabilityport.ReadRoute, error) {
	return f()
}

type IDs func() (string, error)

func (f IDs) NewID() (string, error) {
	return f()
}

type Engine func() capabilityport.MutationEngine

func (f Engine) Engine() capabilityport.MutationEngine {
	return f()
}

type Digester func() clientport.MutationDigester

func (f Digester) Digester() clientport.MutationDigester {
	return f()
}

type Writer func() writecap.Writer

func (f Writer) WriterName() writecap.Writer {
	return f()
}

type Commands func() commandcap.Writer

func (f Commands) CommandWriter() commandcap.Writer {
	return f()
}

type Ready func() bool

func (f Ready) Ready() bool {
	return f()
}

type Builder func(publicationcap.Gate, func() bool) (func(string) error, error)

func (f Builder) BuildClaims(p capabilityport.ClaimsParams) (capabilityport.Operations, error) {
	c, err := f(p.State.(publicationcap.Gate), p.Root.Unknown)
	if c == nil {
		return nil, err
	}
	return Consume(c), err
}

func (Engine) Digester() clientport.MutationDigester {
	panic("unexpected digester")
}
func (Digester) Engine() capabilityport.MutationEngine {
	panic("unexpected engine")
}

type Observe func(process.Seal) (clientport.ObservationWorkspace, error)

func (f Observe) Observe(s process.Seal) (clientport.ObservationWorkspace, error) {
	return f(s)
}
