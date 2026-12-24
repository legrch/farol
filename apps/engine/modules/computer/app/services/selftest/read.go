package selftest

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
)

// BeginReadCommand enters run's fixture read. EditHash is the digest the
// durable fixture edit publishes.
type BeginReadCommand struct {
	Run      *Run
	EditHash string
}

// BeginReadResult is one fixture read inside the run fence and the custody it may
// borrow while the fence is held.
type BeginReadResult struct {
	*Call
	Binding store.ScratchReadBinding
}

// BeginRead borrows the scratch and edited file custody when run is fenced,
// its own creation is settled, and its durable edit is held. Ordinary read
// admission and final disclosure remain with the selected connector lease.
func (v *Service) BeginRead(ctx context.Context, cmd BeginReadCommand) (*BeginReadResult, error) {
	s, r := v.s, cmd.Run
	var out *BeginReadResult
	v.ledger.With(func(h repo.LedgerHeld[*Attempt]) {
		if !s.fenced(h, r) {
			return
		}
		_, e, ok := own(h, r)
		if !ok || e.Edit.Workspace != r.workspace || !r.scratchHeld() || r.fixtureCustody == nil || !r.fixtureFileIdentity.Valid() || r.fixtureFileHash != cmd.EditHash || !r.fixtureEditStarted || !v.valid(r.fixtureOperation) {
			return
		}
		binding := store.ScratchReadBinding{RunID: r.operation, Directory: r.scratchIdentity, File: r.fixtureFileIdentity, DirectoryHold: r.scratchCustody, FileHold: r.fixtureCustody}
		out = &BeginReadResult{Call: v.call(ctx, r, r.enter(), false, nil), Binding: binding}
	})
	if out == nil {
		return nil, ErrUnavailable
	}
	return out, nil
}
