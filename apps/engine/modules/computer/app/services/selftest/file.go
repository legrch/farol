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

// BeginFileCommand enters run's fixture write, or its edit. WriteHash is the
// digest a durable fixture write records, which an edit requires.
type BeginFileCommand struct {
	Run       *Run
	Edit      bool
	WriteHash string
}

// BeginFileResult is one fixture mutation inside the run fence: the original
// creation's generation, the scratch directory's custody and identity and,
// for an edit, the written file's custody and published identity.
type BeginFileResult struct {
	*Call
	Generation uint64
	Directory  store.ScratchDirectoryCustody
	Identity   mutation.DirectoryIdentity
	Previous   store.ScratchFileCustody
	File       mutation.DirectoryIdentity
}

// BeginFile enters one fixed fixture mutation, at most once of each kind,
// when run is fenced, holds its scratch, and its own creation is settled with
// its engine. An edit also requires the durable write's file held. Every
// other record must be eligible for staging beside.
func (v *Service) BeginFile(ctx context.Context, cmd BeginFileCommand) (*BeginFileResult, error) {
	s, r := v.s, cmd.Run
	var out *BeginFileResult
	v.ledger.With(func(h repo.LedgerHeld[*Attempt]) {
		if !s.fenced(h, r) || !r.scratchHeld() {
			return
		}
		a, e, ok := own(h, r)
		if !ok || a.st.engine == nil || e.Edit.Workspace != r.workspace || cmd.Edit && (r.fixtureEditStarted || r.fixtureWriteHash != cmd.WriteHash || !r.fixtureFileIdentity.Valid() || r.fixtureCustody == nil) || !cmd.Edit && r.fixtureWriteStarted {
			return
		}
		if !priorsEligible(h, r.operation) {
			return
		}
		if cmd.Edit {
			r.fixtureEditStarted = true
		} else {
			r.fixtureWriteStarted = true
		}
		out = &BeginFileResult{Call: v.call(ctx, r, r.enter(), false, nil), Generation: e.Edit.Generation, Directory: r.scratchCustody, Identity: r.scratchIdentity, Previous: r.fixtureCustody, File: r.fixtureFileIdentity}
	})
	if out == nil {
		return nil, ErrUnavailable
	}
	return out, nil
}

// DropFileCustodyCommand forgets Run's previous file custody.
type DropFileCustodyCommand struct{ Run *Run }

// DropFileCustodyResult is empty: the custody is forgotten.
type DropFileCustodyResult struct{}

// DropFileCustody forgets the previous file custody once its close was
// attempted; it is never closed a second time. Only the current run's
// custody is forgotten: another Run, a copy or a released run is refused
// with ErrUnavailable and every custody kept.
func (v *Service) DropFileCustody(_ context.Context, cmd DropFileCustodyCommand) (*DropFileCustodyResult, error) {
	dropped := false
	v.ledger.With(func(repo.LedgerHeld[*Attempt]) {
		if dropped = v.s.current(cmd.Run); dropped {
			cmd.Run.fixtureCustody = nil
		}
	})
	if !dropped {
		return nil, ErrUnavailable
	}
	return &DropFileCustodyResult{}, nil
}

// KeepFileCommand keeps a confirmed fixture publication: its custody, its
// published identity and digest, and its exact durable operation. Write
// also records the digest as the durable write's.
type KeepFileCommand struct {
	Run       *Run
	Custody   store.ScratchFileCustody
	File      mutation.DirectoryIdentity
	Hash      string
	Operation string
	Write     bool
}

// KeepFileResult is empty: the publication is kept.
type KeepFileResult struct{}

// KeepFile keeps the confirmed publication on the run. Only the current
// run keeps it: another Run, a copy or a released run is refused with
// ErrUnavailable and its custody left as it was.
func (v *Service) KeepFile(_ context.Context, cmd KeepFileCommand) (*KeepFileResult, error) {
	r, kept := cmd.Run, false
	v.ledger.With(func(repo.LedgerHeld[*Attempt]) {
		if kept = v.s.current(r); !kept {
			return
		}
		r.fixtureCustody, r.fixtureFileIdentity, r.fixtureFileHash, r.fixtureOperation = cmd.Custody, cmd.File, cmd.Hash, cmd.Operation
		if cmd.Write {
			r.fixtureWriteHash = cmd.Hash
		}
	})
	if !kept {
		return nil, ErrUnavailable
	}
	return &KeepFileResult{}, nil
}
