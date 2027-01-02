package command

import (
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

// Admit reopens command admission under the same gate that Begin uses.
// Recheck the retained evidence even if the last withdrawal succeeded.
func (r *Capability) Admit(client identity.Client) error {
	c, err := r.read()
	if err != nil || c.d.Ledger == nil || !client.Valid() {
		return uncertain()
	}
	var admitted bool
	c.d.Ledger.WithGate(func(held repoport.LedgerHeld[*Attempt]) {
		admitted = verifyDrain(held, client) && held.State().Reopen(client)
	})
	if !admitted {
		return uncertain()
	}
	return nil
}
