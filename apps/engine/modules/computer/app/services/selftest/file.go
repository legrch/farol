package selftest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// FileHash is the hex SHA-256 digest of a fixture file's content.
func FileHash(content string) string {
	digest := sha256.Sum256([]byte(content))
	return hex.EncodeToString(digest[:])
}

// fileCall is one fixture mutation inside the run fence: the original
// creation's generation, the scratch directory's custody and identity and,
// for an edit, the written file's custody and published identity.
type fileCall struct {
	*call
	generation uint64
	directory  store.ScratchDirectoryCustody
	identity   mutation.DirectoryIdentity
	previous   store.ScratchFileCustody
	file       mutation.DirectoryIdentity
}

// beginFile enters run's fixture write, or its edit, at most once of each kind,
// when run is fenced, holds its scratch, and its own creation is settled with
// its engine. An edit also requires the durable write's file held, under
// writeHash, the digest a durable fixture write records. Every
// other record must be eligible for staging beside.
func (v *Service) beginFile(ctx context.Context, r *Run, edit bool, writeHash string) (*fileCall, error) {
	s := v.s
	var out *fileCall
	v.ledger.With(func(h repo.LedgerHeld[*Attempt]) {
		if !s.fenced(h, r) || !r.scratchHeld() {
			return
		}
		a, e, ok := own(h, r)
		if !ok || a.st.engine == nil || e.Edit.Workspace != r.workspace || edit && (r.fixtureEditStarted || r.fixtureWriteHash != writeHash || !r.fixtureFileIdentity.Valid() || r.fixtureCustody == nil) || !edit && r.fixtureWriteStarted {
			return
		}
		if !priorsEligible(h, r.operation) {
			return
		}
		if edit {
			r.fixtureEditStarted = true
		} else {
			r.fixtureWriteStarted = true
		}
		out = &fileCall{call: v.call(ctx, r, r.enter(), false, nil), generation: e.Edit.Generation, directory: r.scratchCustody, identity: r.scratchIdentity, previous: r.fixtureCustody, file: r.fixtureFileIdentity}
	})
	if out == nil {
		return nil, ErrUnavailable
	}
	return out, nil
}

// dropFileCustody forgets the previous file custody once its close was
// attempted; it is never closed a second time. Only the current run's
// custody is forgotten: another Run, a copy or a released run is refused
// with ErrUnavailable and every custody kept.
func (v *Service) dropFileCustody(run *Run) error {
	dropped := false
	v.ledger.With(func(repo.LedgerHeld[*Attempt]) {
		if dropped = v.s.current(run); dropped {
			run.fixtureCustody = nil
		}
	})
	if !dropped {
		return ErrUnavailable
	}
	return nil
}

// keptFile is a confirmed fixture publication: its custody, its published
// identity and digest, and its exact durable operation. write also records
// the digest as the durable write's.
type keptFile struct {
	custody   store.ScratchFileCustody
	file      mutation.DirectoryIdentity
	hash      string
	operation string
	write     bool
}

// keepFile keeps the confirmed publication on the run. Only the current
// run keeps it: another Run, a copy or a released run is refused with
// ErrUnavailable and its custody left as it was.
func (v *Service) keepFile(r *Run, publication keptFile) error {
	kept := false
	v.ledger.With(func(repo.LedgerHeld[*Attempt]) {
		if kept = v.s.current(r); !kept {
			return
		}
		r.fixtureCustody, r.fixtureFileIdentity, r.fixtureFileHash, r.fixtureOperation = publication.custody, publication.file, publication.hash, publication.operation
		if publication.write {
			r.fixtureWriteHash = publication.hash
		}
	})
	if !kept {
		return ErrUnavailable
	}
	return nil
}
