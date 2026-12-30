package session

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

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
// slot under a nil home reports presence alone.
func PortOf[A any](slot *Slot[A], home *SlotHome[A]) SlotPort[A] {
	return SlotPort[A]{slot: slot, home: home}
}

// Present, Guarded and Attached are the slot's presence facts the self-test
// reads.
func (p SlotPort[A]) Present() bool { return p.slot != nil }
func (p SlotPort[A]) Guarded() bool {
	return p.slot != nil && p.home != nil && p.home.Guarded(p.slot.Attachment())
}
func (p SlotPort[A]) Attached() bool {
	return p.slot != nil && p.home != nil && p.home.Routed(p.slot.Attachment())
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

// join runs after Reconnect and the final recovery checks. A resumed slot
// must match both the original configuration and the entire policy.
func (s *Service[A]) join(slot *Slot[A], ceiling connector.ExecutionCeiling, prior *background) (*background, error) {
	if prior != nil {
		if prior.host.ConnectionID() != slot.host.ConnectionID() || !authority.SameParticipantCeiling(prior.seal, ceiling.Participant) || !authority.SameApprovalPolicy(prior.approval, ceiling.Approval) {
			return nil, s.unavailable()
		}
		return prior, nil
	}
	if ceiling.Participant.Grant.Commands != authority.FullCommands {
		return nil, nil
	}
	_, revoke := s.parts.Guard(slot.host, slot.publication, connector.PublicationFence(slot.publication))
	guard, ok := revoke.(capability.CurrentConnectorGuard)
	if !ok {
		if revoke != nil {
			revoke.Close()
		}
		return nil, s.unavailable()
	}
	return &background{host: slot.host, seal: ceiling.Participant.Clone(), approval: ceiling.Approval.Clone(), journal: s.journal, guard: guard, revoke: revoke, clock: s.clock}, nil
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
