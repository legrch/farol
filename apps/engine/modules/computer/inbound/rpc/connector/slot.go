package connector

import (
	"context"
	"sync"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	connectorsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/execution"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	processct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/process"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// Parts are the parts of one slot the session service never inspects: the host
// guard and concrete owner, the route with its socket methods and built renewal
// scope, and the renewal scope once the slot started. The ports write each
// field once, in that order.
type Parts struct {
	Guard *publication.Guard
	Owner *connectorsvc.Service
	Route *execution.Route
	// Scratch reads a self-test's fixture in the files Route serves; nil without
	// a workspace.
	Scratch store.ScratchReader
	Methods map[string]envelope.Method
	publication.Renewals
}

// SlotRoute is the native workspace a slot's route serves now, the fixture reads
// of the same files, and the read of that route.
func SlotRoute[S interface{ Attachment() *Parts }](slot S) (store.Workspace, store.ScratchReader, func() *execution.Route) {
	return slot.Attachment().Route.Workspace, slot.Attachment().Scratch, func() *execution.Route { return slot.Attachment().Route }
}

// Slot is one connector incarnation. Its pointer is its identity.
type Slot = session.Slot[*Parts]

// SlotPort is slot as the connector operations use it. A nil connector gives a
// slot without a root, which is never ready.
func (c *Connector) SlotPort(slot *Slot) session.SlotPort[*Parts] {
	if c == nil {
		return session.PortOf(slot, &rootless)
	}
	return session.PortOf(slot, c.home)
}

// homeOf is one root as its slots' ports ask it. Compose makes it once: ports
// compare it.
func homeOf(c *Connector) *session.SlotHome[*Parts] {
	home := partsHome()
	home.Composed = func() bool { return c.Dependencies.Publications != nil }
	home.Writes = func() bool {
		edits := c.writer().Edits
		return edits.Records != nil && edits.Joined
	}
	home.Joins = func(p *Parts) bool { return p.Guard.Joins(c.Dependencies.Publications) }
	return &home
}

// rootless is the home of the slots of no connector: their attachments read the
// same and nothing is composed over them.
var rootless = func() session.SlotHome[*Parts] {
	home := partsHome()
	home.Composed = func() bool { return false }
	return home
}()

// partsHome is what a slot's home reads from the slot's own parts.
func partsHome() session.SlotHome[*Parts] {
	return session.SlotHome[*Parts]{
		Guarded: func(p *Parts) bool { return p.Guard != nil },
		Routed:  func(p *Parts) bool { return p.Route != nil },
		Issues:  func(p *Parts) bool { return p.Route.Issuer != nil },
		Sealed:  func(p *Parts) authority.Approval { return p.Route.Sealed },
		Admit: func(ctx context.Context, p *Parts, kind authority.Capability) (capability.Execution, error) {
			lease, err := p.Route.Admit(ctx, kind)
			if err != nil {
				return nil, err
			}
			return lease, nil
		},
		Current: func(ctx context.Context, p *Parts, host domain.Host, inspect func(bool) error) error {
			return p.Guard.WithConnectorCurrent(ctx, host, inspect)
		},
	}
}

// Guard builds the slot's host guard; the slot's parts hold it from here on.
func (c *Connector) Guard(host domain.Host, bound domain.Publication, fence uint64) (*Parts, capability.ConnectorRevocation) {
	guard := publication.NewGuard(c.Dependencies.Publications, &sync.Mutex{}, c.Lifetime, host, bound, fence)
	return &Parts{Guard: guard}, guard
}

// Owner builds the slot's participant owner over its guard.
func (c *Connector) Owner(parts *Parts, launch repo.ConnectorLaunch) (capability.ConnectorParticipant, error) {
	owner, err := connectorsvc.New(&sync.Mutex{}, c.Journal, parts.Guard, c.Clock, launch)
	if err != nil {
		return nil, err
	}
	parts.Owner = owner
	return connectorsvc.Borrow(owner), nil
}

// Route builds the slot's execution route and socket methods. The handlers are
// bound to the slot.
func (c *Connector) Route(parts *Parts, slot *Slot, ceiling domain.ExecutionCeiling) (*domain.CodexRead, error) {
	native := c.Native()
	route, err := execution.NewRoute(c.Journal, connectorsvc.Borrow(parts.Owner), execution.Ceiling{Participant: ceiling.Participant, Approval: ceiling.Approval}, native, c.Clock)
	if err != nil {
		return nil, workspacect.StoreUnavailable()
	}
	parts.Route, parts.Scratch = route, native
	id := c.Identify()
	served, authorize := c.Workspace(route, peerOf(id))
	renewal := &publication.Renewal{Owner: connectorsvc.Borrow(parts.Owner), Publication: slot.Publication(), Host: slot.Host(), Seal: ceiling}
	route.BeforeAdmission = func(ctx context.Context) error {
		_, err := c.Dependencies.Publications.Refresh(ctx, publication.RefreshCommand{Renewal: renewal})
		return err
	}
	var read *domain.CodexRead
	methods, err := SocketMethods{
		Workspace:    func() (map[string]envelope.Method, error) { return served, nil },
		Verification: func() (map[string]envelope.Method, error) { return c.Verifies(c.Service, slot) },
		Reads: func() (map[string]envelope.Method, error) {
			if c.Reads == nil {
				return nil, nil
			}
			added, selection, err := c.Reads(slot)
			read = selection
			return added, err
		},
		Editing: func() bool { return c.writer().Edits.Records != nil },
		Edits:   func() (map[string]envelope.Method, error) { return c.mutationMethods(slot) },
		Selected: func() MethodGroup {
			selected := c.Shell()
			if selected == nil {
				return nil
			}
			return func() (map[string]envelope.Method, error) { return c.processMethods(slot, selected) }
		},
		Log: func() (map[string]envelope.Method, error) {
			if c.Log == nil {
				return nil, nil
			}
			return c.Log.Socket(authorize), nil
		},
	}.Merge()
	if err != nil {
		return nil, err
	}
	parts.Methods, parts.Built = methods, renewal
	return read, nil
}

// Confirm confirms that a request's execution still names slot.
func (c *Connector) Confirm(slot *Slot) func(context.Context, domain.Execution) error {
	return session.Confirmation[*Parts]{Sessions: c.Service, Slot: slot}.Confirm
}

// mutationMethods are the writes of slot, none where composition serves none.
func (c *Connector) mutationMethods(slot *Slot) (map[string]envelope.Method, error) {
	if c.Mutations == nil {
		return nil, nil
	}
	return c.Mutations(c.Writes, c.SlotPort(slot), c.Confirm(slot))
}

// processMethods are the commands of slot over the selected shell, none where
// composition serves none.
func (c *Connector) processMethods(slot *Slot, selected capability.ShellSelection) (map[string]envelope.Method, error) {
	if c.Processes == nil {
		return nil, nil
	}
	return c.Processes(c.Runs, c.SlotPort(slot), c.Confirm(slot), processsvc.SelectShell(selected, processct.ServiceFailure))
}

// Start starts the slot's endpoint with its socket methods.
func (c *Connector) Start(lifetime context.Context, parts *Parts, binding domain.Binding) (client.ConnectorTransport, error) {
	return c.Dial(lifetime, c.Bound(binding), parts.Methods)
}

// peerOf is the ingress context of a connector identity.
func peerOf(id client.ConnectorIdentity) wire.Context {
	return wire.Context{ProfileId: id.ProfileID, BackendGeneration: id.BackendGeneration}
}
