package document

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// Amend has the publication that serves saved carry what was measured since. Its
// fence stays, so a connector bound to it stays bound. A write that moves what is
// served withdraws first, so the publication in force may be of an earlier
// revision, such as the one a connector started under, and still be the
// document's own.
func (d *Capability) Amend(ctx context.Context, params peerport.AmendParams) (bool, error) {
	saved := params.Saved
	measured := params.Measured

	served := d.Served().Publication
	if served == nil {
		return false, nil
	}
	facts := documentFacts(saved, d.dependencies.Now(), measured)
	amended, err := d.dependencies.Root.Amend(ctx, capabilityport.AmendParams{
		Publication: *served,
		Choose: func(ctx context.Context, approval authority.Approval) (any, error) {
			return d.dependencies.Tasks.Carry(ctx, peerport.CarryParams{
				Facts:    facts,
				Approval: approval,
			})
		},
	})
	if err != nil {
		return false, err
	}
	if amended && d.dependencies.Published != nil {
		d.dependencies.Published.Wake()
	}
	return amended, nil
}
