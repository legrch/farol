package session

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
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

// ChatGPT is currently the only client served by this connector.
func (p SlotPort[A]) ConnectionID() string { return "chatgpt" }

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
