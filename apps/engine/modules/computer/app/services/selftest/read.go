package selftest

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
)

// beginRead enters run's fixture read. It borrows the scratch and edited file
// custody when run is fenced, its own creation is settled, and its durable
// edit is held under editHash, the digest it publishes. The custody may be
// borrowed while the call's fence is held. Ordinary read
// admission and final disclosure remain with the selected connector lease.
func (v *Service) beginRead(ctx context.Context, r *Run, editHash string) (*Call, store.ScratchReadBinding, error) {
	s := v.s
	var out *Call
	var binding store.ScratchReadBinding
	v.ledger.With(func(h repo.LedgerHeld[*Attempt]) {
		if !s.fenced(h, r) {
			return
		}
		_, e, ok := own(h, r)
		if !ok || e.Edit.Workspace != r.workspace || !r.scratchHeld() || r.fixtureCustody == nil || !r.fixtureFileIdentity.Valid() || r.fixtureFileHash != editHash || !r.fixtureEditStarted || !v.valid(r.fixtureOperation) {
			return
		}
		binding = store.ScratchReadBinding{RunID: r.operation, Directory: r.scratchIdentity, File: r.fixtureFileIdentity, DirectoryHold: r.scratchCustody, FileHold: r.fixtureCustody}
		out = v.call(ctx, r, r.enter(), false, nil)
	})
	if out == nil {
		return nil, store.ScratchReadBinding{}, ErrUnavailable
	}
	return out, binding, nil
}
