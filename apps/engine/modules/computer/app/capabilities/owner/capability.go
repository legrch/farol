// Package owner is the writes of one root: the one owner of its edits and its
// commands over one operation ledger. A runtime without one holds a nil
// Capability, whose every surface refuses.
package owner

import (
	"github.com/legrch/farol/apps/engine/kernel/app/port/gate"
	claimcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	commandcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/command"
	ledgercap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/ledger"
	mutationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/mutation"
	writecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/write"
	workspacedomain "github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// Dependencies are what one root supplies the owner of its writes.
type Dependencies struct {
	// Root is what the engines are made of. Its Gate gives a fresh lock at each
	// call: the engines, the ledger and the delivery each hold their own.
	Root mutationcap.Dependencies
	// Claim consumes one operation ID in the root's one claim set, Claims.
	Claim  func(string) error
	Claims *claimcap.Capability
	// Valid accepts an identifier and NewID mints one.
	Valid func(string) bool
	NewID func() (string, error)
}

// Capability composes a qualified exclusive journal/native owner of one root. Its
// bounded operation ledger also owns prepared external connector attempts;
// closing a connector must not discard their uncertainty or retirement fences.
// It never provisions/migrates storage or translates legacy Settings Task IDs.
// NativeRuntime owns this journal only in a qualified version 2 profile. The
// host route and legacy writer cutover have separate acceptance gates.
type Capability struct {
	mutationcap.Dependencies
	// The one ledger owns the records, their admission state and the one
	// ledger lock.
	*ledgercap.Capability[*writecap.Attempt, *commandcap.Attempt]
	// These outlive a root that is gone. A nil owner has no valid and no newID.
	locks func() gate.Gate
	valid func(string) bool
	newID func() (string, error)
}

// New joins the root to one ledger after checking the required engines.
func New(d Dependencies) (*Capability, error) {
	if d.Valid == nil || d.NewID == nil || d.Root.Complete(d.Valid) != nil {
		return nil, workspacedomain.Unavailable()
	}
	o := &Capability{Dependencies: d.Root, locks: d.Root.Gate, valid: d.Valid, newID: d.NewID}
	if err := o.compose(d.Claim, d.Claims); err != nil {
		return nil, workspacedomain.Unavailable()
	}
	return o, nil
}

// compose builds the owner's one ledger over its own lock and its root's claim
// set.
func (o *Capability) compose(verify func(string) error, claims *claimcap.Capability) (err error) {
	o.Capability, err = ledgercap.New[*writecap.Attempt, *commandcap.Attempt](ledgercap.Dependencies{Gate: o.locks(), Claims: claims,
		Ready: o.Ready}, verify)
	return err
}

// own is this owner, and for a runtime without one an owner of nothing, whose
// every surface refuses.
func (o *Capability) own() *Capability {
	if o == nil {
		return &Capability{locks: func() gate.Gate { return nil }}
	}
	return o
}

// engine is the engine of one edit over this owner's root as it is now.
func (o *Capability) engine() *mutationcap.Capability {
	return mutationcap.New(o.Dependencies)
}
