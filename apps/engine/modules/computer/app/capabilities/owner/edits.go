package owner

import (
	editcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/edit"
)

// Edits is the owner of the edits over this owner's ledger, approval and engine.
// A nil owner has one that refuses.
func (o *Capability) Edits() *editcap.Capability {
	o = o.own()
	return editcap.New(editcap.Deps{
		Ledger: o.Capability,
		Renew:  o.Renew,
		Sizes:  o,
		Engine: o,
	})
}
