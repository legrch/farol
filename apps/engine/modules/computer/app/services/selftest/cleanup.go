package selftest

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// cleanupCall is run's one cleanup: the stage owner it runs under, the scratch
// directory's custody and identity and, when the fixture file was written,
// that file's custody, identity, durable operation and digest.
type cleanupCall struct {
	*Call
	owner         StageOwner
	directory     store.ScratchDirectoryCustody
	identity      mutation.DirectoryIdentity
	hasFile       bool
	file          store.ScratchFileCustody
	fileIdentity  mutation.DirectoryIdentity
	fileOperation string
	fileHash      string
}

// Finish ends the cleanup. A durable completed cleanup releases the run's
// fence in the same critical section, unless a stage is held; anything else
// keeps it, with the original fixture. Only the first Finish or End, from
// any copy, ends it.
func (c *cleanupCall) Finish(completed bool) { c.end(completed) }

// beginCleanup enters the cleanup once, never retried, for the Computer
// generation the run's creation was made under, when run is fenced,
// the stage owner is configured, run holds its scratch, and its own creation
// is settled with its engine under generation. Every other record must be
// eligible for cleanup beside; a process run itself started must have its
// descendants confirmed gone. A file the run began to write must be fully
// held.
func (v *Service) beginCleanup(ctx context.Context, r *Run, generation uint64) (*cleanupCall, error) {
	s := v.s
	var out *cleanupCall
	v.ledger.With(func(h repo.LedgerHeld[*Attempt]) {
		if !s.fenced(h, r) || s.owner == nil || !r.scratchHeld() {
			return
		}
		a, e, ok := own(h, r)
		if !ok || a.st.engine == nil || e.Edit.Workspace != r.workspace || e.Edit.Generation != generation {
			return
		}
		eligible := true
		h.Records()(func(id string, e ledger.Entry, owner *ledger.RunToken) bool {
			if id != r.operation && !ledger.CleanupEligible(e, owner == r.Owner()) {
				eligible = false
			}
			return eligible
		})
		if !eligible {
			return
		}
		hasFile := r.fixtureFileIdentity.Valid() && r.fixtureFileHash != "" && r.fixtureOperation != "" && r.fixtureCustody != nil
		if (r.fixtureWriteStarted || r.fixtureFileIdentity.Valid() || r.fixtureFileHash != "") && !hasFile {
			return
		}
		r.cleanupStarted = true
		c := &cleanupCall{owner: s.owner, directory: r.scratchCustody, identity: r.scratchIdentity, hasFile: hasFile,
			file: r.fixtureCustody, fileIdentity: r.fixtureFileIdentity, fileOperation: r.fixtureOperation, fileHash: r.fixtureFileHash}
		c.Call = v.call(ctx, r, r.enter(), true, func(_ repo.LedgerHeld[*Attempt], completed bool) {
			if completed && s.run == r && !s.stagePending {
				s.release(r)
			}
		})
		out = c
	})
	if out == nil {
		return nil, ErrUnavailable
	}
	return out, nil
}

// dropCustody forgets the scratch directory's custody, and with file the
// fixture file's, once their close was attempted: the original attempt owns
// that close even when its result is unknown, so shutdown never closes them
// a second time. Only the current run's custody is forgotten: another Run,
// a copy or a released run is refused with ErrUnavailable and every custody
// kept.
func (v *Service) dropCustody(run *Run, file bool) error {
	dropped := false
	v.ledger.With(func(repo.LedgerHeld[*Attempt]) {
		if dropped = v.s.current(run); !dropped {
			return
		}
		run.scratchCustody = nil
		if file {
			run.fixtureCustody = nil
		}
	})
	if !dropped {
		return ErrUnavailable
	}
	return nil
}
