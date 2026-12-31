package owner

import (
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/edit"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// Edits is the owner of the edits over this owner's ledger, approval and engine.
// A nil owner has one that refuses.
func (o *Capability) Edits() *edit.Capability {
	o = o.own()
	return edit.New(edit.Dependencies{Ledger: o.Capability, Renew: o.Renew, Valid: o.valid,
		Sizes:  func() client.MutationDigester { return o.Writes.Digester },
		Engine: func() capability.SettingsEngine { return o.engine() }})
}
