package session

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

// Slot is the one connector slot of this backend lifetime. It is not endpoint
// discovery or a second authority journal; MCP attachments never construct or
// replace it. Only the Capability writes it, inside its admission. A *Slot is a
// stable identity for the slot's whole life: handlers bound to one slot
// compare it with the current one.
//
// A carries the parts the Capability never inspects (for boot: the concrete
// guard, owner, route and renewal scope). The accessors return copies; none
// hands out a pointer into slot state.
type Slot[A any] struct {
	guard            capability.ConnectorRevocation
	host             connector.Host
	publication      wire.Publication
	owner            capability.ConnectorOwner
	transport        client.ConnectorTransport
	opened           connector.Opened
	attachment       A
	closing          bool
	closeErr         error
	startupUncertain bool
	participantID    string // What this slot's publication would have written.
	renewalCancel    context.CancelFunc
	renewalDone      chan struct{}

	// Known only after a successful Open; a clean ordinary Close retains it.
	participant *participant
}

// slotSpec is what an Open knows when it installs its slot, before the first
// possible publication. Only Open and the test Fixture install a slot.
type slotSpec[A any] struct {
	Guard         capability.ConnectorRevocation
	Host          connector.Host
	Publication   wire.Publication
	Owner         capability.ConnectorOwner
	Attachment    A
	ParticipantID string
}

// Host is the exact host lifetime of the slot's guard.
func (s *Slot[A]) Host() connector.Host { return s.host }

// Publication is the authority publication the slot's guard is bound to.
func (s *Slot[A]) Publication() wire.Publication { return s.publication }

// Opened is everything the slot's Open has reported so far. It copies the
// whole value, so only a holder of the admission may call it before Open has
// returned; a handler that may run during Open reads Binding or Execution.
func (s *Slot[A]) Opened() connector.Opened { return s.opened }

// Binding is the binding of the slot's endpoint. Open writes it before the
// endpoint is reachable and never after.
func (s *Slot[A]) Binding() wire.Binding { return s.opened.Endpoint.Binding }

// Execution is the execution the slot's Open reported. Open writes it before
// the endpoint is reachable and never after.
func (s *Slot[A]) Execution() wire.Execution { return s.opened.Execution }

// Attachment returns the parts the Capability never inspects. It is set once,
// when the slot is installed; a pointer attachment lets its owner write single
// fields that handlers running without the admission do not read.
func (s *Slot[A]) Attachment() A { return s.attachment }

// Transport is the slot's started endpoint, nil before the start.
func (s *Slot[A]) Transport() client.ConnectorTransport { return s.transport }

// Closing reports that a Close of this slot has begun.
func (s *Slot[A]) Closing() bool { return s.closing }

// retire removes the files of a slot's closed endpoint where nothing reads them
// again.
func (s *Slot[A]) retire(clientGone bool) {
	if clientGone && s.transport != nil {
		s.transport.Retire()
	}
}

// observable reports that the slot may answer an observation naming binding:
// no Close has begun, its Open completed, and the binding is its own.
func (s *Slot[A]) observable(binding wire.Binding) bool {
	return !s.closing && !s.startupUncertain && s.opened.Endpoint.Binding == binding
}

// SlotHandle names one slot by identity. A *Slot is a stable identity for the
// slot's whole life, so an operation compares a handle with the current slot
// by identity, never by the slot's binding or execution, which two slots can
// share. The handle reads only what Open wrote before the slot was reachable.
//
// It is temporary: the handlers that carry it still call code that is bound to
// the slot itself, and it goes when the mutation and process
// families take their own operations (P8, P9).
type SlotHandle interface {
	Binding() wire.Binding
	Execution() wire.Execution
}

var _ SlotHandle = (*Slot[struct{}])(nil)

// SlotHome is the root of a slot as the connector operations ask it, in narrow
// functions composition gives. Each is asked when a method needs it and never
// before, so the root's answers are those of that moment.
type SlotHome[A any] struct {
	// Composed reports that the root has its publications.
	Composed func() bool
	// Writes reports that the root has its own mutation owner now.
	Writes func() bool

	// The rest read one slot's attachment. Guarded reports a host guard, Joins
	// that the guard is bound to this root, Routed an execution route and Issues
	// that route's issuer. Joins is asked only of a guarded attachment, and
	// Issues only of a routed one.
	Guarded, Joins, Routed, Issues func(A) bool
	Sealed                         func(A) authority.Approval
	Admit                          func(context.Context, A, authority.Capability) (capability.Execution, error)
	Current                        func(context.Context, A, connector.Host, func(bool) error) error
}

// SlotPort is one live slot as the connector operations use it. It is
// comparable: two values are the same connector incarnation exactly when they
// are equal.
type SlotPort[A any] struct {
	slot *Slot[A]
	home *SlotHome[A]
}

// PortOf is slot under the root home answers for. A nil slot is no slot, and a
// slot under a nil home has no facts.
func PortOf[A any](slot *Slot[A], home *SlotHome[A]) SlotPort[A] {
	return SlotPort[A]{slot: slot, home: home}
}

// ConnectionID comes from the trusted Settings generation of this Open.
func (p SlotPort[A]) ConnectionID() string { return p.slot.host.ConnectionID() }

func (p SlotPort[A]) Host() connector.Host          { return p.slot.Host() }
func (p SlotPort[A]) Publication() wire.Publication { return p.slot.Publication() }
func (p SlotPort[A]) Execution() wire.Execution     { return p.slot.Execution() }
func (p SlotPort[A]) Binding() wire.Binding         { return p.slot.Binding() }
func (p SlotPort[A]) Commands() authority.Commands  { return p.slot.opened.Commands }
func (p SlotPort[A]) Sealed() authority.Approval    { return p.home.Sealed(p.slot.Attachment()) }

// Routed reports a slot of a root whose route can admit.
func (p SlotPort[A]) Routed() bool {
	return p.slot != nil && p.home != nil && p.home.Composed() &&
		p.home.Routed(p.slot.Attachment()) && p.home.Issues(p.slot.Attachment())
}

// Ready reports a routed slot whose guard joins this root and whose root has
// its own mutation owner.
func (p SlotPort[A]) Ready() bool {
	if p.slot == nil || p.home == nil || !p.home.Composed() {
		return false
	}
	return p.home.Writes() &&
		p.home.Guarded(p.slot.Attachment()) && p.home.Joins(p.slot.Attachment()) &&
		p.home.Routed(p.slot.Attachment()) && p.home.Issues(p.slot.Attachment())
}

// Admit admits one lease on the slot's route.
func (p SlotPort[A]) Admit(ctx context.Context, kind authority.Capability) (capability.Execution, error) {
	return p.home.Admit(ctx, p.slot.Attachment(), kind)
}

// Current runs inspect while the slot's host is current.
func (p SlotPort[A]) Current(ctx context.Context, inspect func(bool) error) error {
	return p.home.Current(ctx, p.slot.Attachment(), p.slot.Host(), inspect)
}

// A background guard belongs to a verified participant, not to its socket.
// It can check an existing execution but cannot admit a request or renew it.
type background struct {
	host     connector.Host
	seal     authority.Participant
	approval authority.Approval
	journal  repo.AccessRepository
	guard    capability.CurrentConnectorGuard
	revoke   capability.ConnectorRevocation
	clock    port.Clock
}

func (b *background) close() {
	if b != nil {
		b.revoke.Close()
	}
}

type running struct {
	owner    *background
	binding  authority.Binding
	deadline time.Time
}

// Background binds only the original admitted Shell operation. External calls
// still enter the current slot and never use this guard for disclosure.
func (p SlotPort[A]) Background(lease capability.Execution) capability.Execution {
	participant := p.slot.participant
	if participant == nil || participant.background == nil || lease == nil {
		return nil
	}
	b := participant.background
	binding := lease.Binding()
	if binding.ParticipantID != b.seal.ParticipantID || binding.Identity != b.seal.Grant.Identity || binding.TurnID != p.Execution().TurnID || p.ConnectionID() != b.host.ConnectionID() {
		return nil
	}
	return running{owner: b, binding: binding, deadline: lease.Deadline()}
}

func (r running) Binding() authority.Binding { return r.binding }
func (r running) Deadline() time.Time        { return r.deadline }

func (r running) WithSnapshot(ctx context.Context, id string, inspect func(port.AccessSnapshot) error) error {
	b := r.owner
	denied := authority.Fail("AUTHORITY_TASK_MISMATCH", "task-grant")
	if id != r.binding.ParticipantID || inspect == nil {
		return denied
	}
	return b.journal.WithSnapshot(ctx, id, func(v port.AccessSnapshot) error {
		if v.Participant == nil || v.Approval == nil || !authority.SameParticipantCeiling(*v.Participant, b.seal) || !authority.SameApprovalPolicy(*v.Approval, b.approval) {
			return denied
		}
		return b.guard.WithConnectorCurrent(ctx, b.host, func(current bool) error {
			now := b.clock.Now()
			if !current || ctx.Err() != nil {
				return denied
			}
			if !now.Before(r.deadline) || !now.Before(v.Approval.ExpiresAt) {
				return authority.Fail("AUTHORITY_EXPIRED", "task-grant")
			}
			// The admitted lease, not the outer publication, fixes execution time.
			participant := b.seal.Clone()
			participant.Grant.ExpiresAt = r.deadline
			return inspect(port.AccessSnapshot{Participant: &participant, Approval: v.Approval})
		})
	})
}
