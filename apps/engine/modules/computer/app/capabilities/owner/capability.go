// Package owner is the writes of one root: the one owner of its edits and its
// commands over one operation ledger. A runtime without one holds a nil
// Capability, whose every surface refuses.
package owner

import (
	commandcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/command"
	ledgercap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/ledger"
	mutationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/mutation"
	writecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/write"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// Deps are what one root supplies the owner of its writes.
type Deps struct {
	// Root supplies the write owners. Its gate factory gives a fresh lock at each
	// call: the engines, the ledger and the delivery each hold their own.
	Root mutationcap.Deps
	// Claim consumes one operation ID in the root's one claim set, Claims.
	Claim  capabilityport.Operations
	Claims capabilityport.Claims
	IDs    clientport.IDs
}

// Capability composes a qualified exclusive journal/native owner of one root. Its
// bounded operation ledger also owns prepared external connector attempts;
// closing a connector must not discard their uncertainty or retirement fences.
// It never provisions/migrates storage or translates legacy Settings Task IDs.
// NativeRuntime owns this journal only in a qualified version 2 profile. The
// host route and legacy writer cutover have separate acceptance gates.
type Capability struct {
	mutationcap.Deps
	// The one ledger owns the records, their admission state and the one
	// ledger lock.
	*ledgercap.Capability[*writecap.Attempt, *commandcap.Attempt]
	// A missing owner has no locks or minted IDs.
	locks capabilityport.GateFactory
	ids   clientport.IDs
}

// New joins the root to one ledger after checking the required engines.
func New(d Deps) (*Capability, error) {
	if d.IDs == nil || d.Root.Complete() != nil {
		return nil, workspace.Unavailable()
	}
	o := &Capability{
		Deps:  d.Root,
		locks: d.Root.Gate,
		ids:   d.IDs,
	}
	if err := o.compose(d.Claim, d.Claims); err != nil {
		return nil, workspace.Unavailable()
	}
	return o, nil
}

// compose builds the owner's one ledger over its own lock and its root's claim
// set.
func (o *Capability) compose(verify capabilityport.Operations, claims capabilityport.Claims) (err error) {
	o.Capability, err = ledgercap.New[*writecap.Attempt, *commandcap.Attempt](ledgercap.Deps{
		Gate:   o.locks.NewGate(),
		Claims: claims,
		Ready:  &o.Deps,
	}, verify)
	return err
}

// own is this owner, and for a runtime without one an owner of nothing, whose
// every surface refuses.
func (o *Capability) own() *Capability {
	if o == nil {
		return &Capability{}
	}
	return o
}

// engine is the engine of one edit over this owner's root as it is now.
func (o *Capability) engine() *mutationcap.Capability {
	return mutationcap.New(o.Deps)
}
