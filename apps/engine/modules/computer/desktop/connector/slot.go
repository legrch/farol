package connector

import (
	"context"
	"maps"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	connectorsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/execution"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	processct "github.com/legrch/farol/apps/engine/modules/computer/contracts/process"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// Parts are the parts of one slot the session service never inspects: the host
// guard and concrete owner, the route with its socket methods and built renewal
// scope, and the renewal scope once the slot started. The ports write each
// field once, in that order.
type Parts struct {
	Guard   *publication.Guard
	Owner   *connectorsvc.Service
	Route   *Route
	Methods map[string]envelope.Method
	publication.Renewals
}

// WithPublication runs inspect under the slot owner's current-publication gate;
// bound reports a slot with a task binding. inspect copies values only.
func (p *Parts) WithPublication(ctx context.Context, inspect func(bound bool) error) error {
	return connectorsvc.Borrow(p.Owner).WithCurrent(ctx, func(binding *peer.TaskBinding) error { return inspect(binding != nil) })
}

// Published refuses a slot whose owner has no task binding now.
func (p *Parts) Published(ctx context.Context) error {
	return p.WithPublication(ctx, func(bound bool) error {
		if !bound {
			return workspacect.StoreUnavailable()
		}
		return nil
	})
}

// ReadLease is Lease for a read.
func (p *Parts) ReadLease(ctx context.Context) (time.Time, func(context.Context) error, error) {
	return p.Lease(ctx, authority.Read)
}

// Lease admits one lease of kind on the slot's route for one socket operation
// of another module: its deadline, and a check that it still holds.
func (p *Parts) Lease(ctx context.Context, kind authority.Capability) (time.Time, func(context.Context) error, error) {
	lease, err := p.Route.Admit(ctx, kind)
	if err != nil {
		return time.Time{}, nil, err
	}
	return lease.Deadline(), func(ctx context.Context) error {
		return lease.WithSnapshot(ctx, lease.Binding().ParticipantID, func(port.AccessSnapshot) error { return nil })
	}, nil
}

// SlotRoute is the native workspace a slot's route serves now, and the read of
// that route.
func SlotRoute[S interface{ Attachment() *Parts }](slot S) (store.Workspace, func() *Route) {
	return slot.Attachment().Route.Workspace, func() *Route { return slot.Attachment().Route }
}

// Slot is one connector incarnation. Its pointer is its identity.
type Slot = session.Slot[*Parts]

// SlotPort is one live slot of this root as the connector operations use it. It
// is comparable: two values are the same connector incarnation exactly when
// they are equal.
type SlotPort struct {
	slot *Slot
	home *Connector
}

// SlotPort is slot as the connector operations use it. A nil connector gives a
// slot without a root, which is never ready.
func (c *Connector) SlotPort(slot *Slot) SlotPort { return SlotPort{slot: slot, home: c} }

// Present, Guarded and Attached are the slot's presence facts the self-test
// reads.
func (p SlotPort) Present() bool  { return p.slot != nil }
func (p SlotPort) Guarded() bool  { return p.slot != nil && p.slot.Attachment().Guard != nil }
func (p SlotPort) Attached() bool { return p.slot != nil && p.slot.Attachment().Route != nil }

func (p SlotPort) Host() repo.ConnectorHost        { return p.slot.Host() }
func (p SlotPort) Publication() domain.Publication { return p.slot.Publication() }
func (p SlotPort) Execution() domain.Execution     { return p.slot.Execution() }
func (p SlotPort) Binding() domain.Binding         { return p.slot.Binding() }
func (p SlotPort) Sealed() authority.Approval      { return p.slot.Attachment().Route.Sealed }

// Routed reports a slot of a root whose route can admit.
func (p SlotPort) Routed() bool {
	return p.slot != nil && p.home != nil && p.home.Dependencies.Publications != nil && p.slot.Attachment().Route != nil && p.slot.Attachment().Route.Issuer != nil
}

// Ready reports a routed slot whose guard joins this root and whose root has
// its own mutation owner.
func (p SlotPort) Ready() bool {
	if p.slot == nil || p.home == nil || p.home.Dependencies.Publications == nil {
		return false
	}
	w := p.home.writer()
	return w.Edits.Records != nil && w.Edits.Joined &&
		p.slot.Attachment().Guard != nil && p.slot.Attachment().Guard.Joins(p.home.Dependencies.Publications) && p.slot.Attachment().Route != nil && p.slot.Attachment().Route.Issuer != nil
}

// Admit admits one lease on the slot's route.
func (p SlotPort) Admit(ctx context.Context, kind authority.Capability) (capability.Execution, error) {
	lease, err := p.slot.Attachment().Route.Admit(ctx, kind)
	if err != nil {
		return nil, err
	}
	return lease, nil
}

// AdmitVerification admits the one lease of a verification on the slot's route.
func (c *Connector) AdmitVerification(ctx context.Context, parts *Parts, catalogue bool) (capability.VerificationLease, error) {
	admit := func(ctx context.Context) (*execution.Lease, error) { return parts.Route.Admit(ctx, authority.List) }
	if catalogue {
		admit = parts.Route.AdmitCatalogue
	}
	lease, err := admit(ctx)
	if err != nil {
		return nil, err
	}
	return lease, nil
}

// Current runs inspect while the slot's host is current.
func (p SlotPort) Current(ctx context.Context, inspect func(bool) error) error {
	return p.slot.Attachment().Guard.WithConnectorCurrent(ctx, p.slot.Host(), inspect)
}

// Guard builds the slot's host guard; the slot's parts hold it from here on.
func (c *Connector) Guard(host repo.ConnectorHost, bound domain.Publication, fence uint64) (*Parts, capability.ConnectorRevocation) {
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
func (c *Connector) Route(parts *Parts, slot *Slot, ceiling capability.ConnectorExecutionCeiling) (*domain.CodexRead, error) {
	route, err := NewRoute(c.Journal, connectorsvc.Borrow(parts.Owner), execution.Ceiling{Participant: ceiling.Participant, Approval: ceiling.Approval}, c.Native(), c.Clock)
	if err != nil {
		return nil, err
	}
	parts.Route = route
	id := c.Identify()
	methods := route.Methods(peerOf(id), c.Typed)
	renewal := &publication.Renewal{Owner: connectorsvc.Borrow(parts.Owner), Publication: slot.Publication(), Host: slot.Host(), Seal: ceiling}
	route.BeforeAdmission = func(ctx context.Context) error {
		_, err := c.Dependencies.Publications.Refresh(ctx, publication.RefreshCommand{Renewal: renewal})
		return err
	}
	verifies, err := c.Verifies(c.Service, slot)
	if err != nil {
		return nil, err
	}
	maps.Copy(methods, verifies)
	var read *domain.CodexRead
	if c.Reads != nil {
		added, selection, err := c.Reads(slot)
		if err != nil {
			return nil, err
		}
		maps.Copy(methods, added)
		read = selection
	}
	if c.writer().Edits.Records != nil {
		writes, err := c.mutationMethods(slot)
		if err != nil {
			return nil, err
		}
		maps.Copy(methods, writes)
		if selected := c.Shell(); selected != nil {
			commands, err := c.processMethods(slot, selected)
			if err != nil {
				return nil, err
			}
			maps.Copy(methods, commands)
		}
	}
	if c.Log != nil {
		maps.Copy(methods, c.Log.Socket(route.ReadAuthorization(c.Typed)))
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
	return c.Mutations(c.Edits().Connector, c.SlotPort(slot), c.Confirm(slot))
}

// processMethods are the commands of slot over the selected shell, none where
// composition serves none.
func (c *Connector) processMethods(slot *Slot, selected capability.ShellSelection) (map[string]envelope.Method, error) {
	if c.Processes == nil {
		return nil, nil
	}
	return c.Processes(c.Commands().Connector, c.SlotPort(slot), c.Confirm(slot), processsvc.SelectShell(selected, processct.ServiceFailure))
}

// Start starts the slot's endpoint with its socket methods.
func (c *Connector) Start(lifetime context.Context, parts *Parts, binding domain.Binding) (client.ConnectorTransport, error) {
	return c.Dial(lifetime, c.Bound(binding), parts.Methods)
}

// peerOf is the ingress context of a connector identity.
func peerOf(id client.ConnectorIdentity) wire.Context {
	return wire.Context{ProfileId: id.ProfileID, BackendGeneration: id.BackendGeneration}
}
