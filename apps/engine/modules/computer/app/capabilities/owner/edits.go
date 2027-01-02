package owner

import (
	editcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/edit"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// Edits is the owner of the edits over this owner's ledger, approval and engine.
// A nil owner has one that refuses.
func (o *Capability) Edits() *editcap.Capability {
	o = o.own()
	return editcap.New(editcap.Deps{
		Ledger: o.Capability,
		Renew:  o.Renew,
		Valid:  o.valid,
		Sizes:  func() clientport.MutationDigester { return o.Writes.Digester },
		Engine: func() capabilityport.SettingsEngine { return o.engine() },
	})
}
