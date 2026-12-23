// Package receipt is the owner of the connector verification receipt: it reads
// it, says whether it answers the running connector's challenge, and clears it
// with a proof that none is left.
package receipt

import (
	"context"
	"errors"

	"github.com/legrch/farol/modules/computer/app/ports/repo"
	domain "github.com/legrch/farol/modules/computer/domain/receipt"
)

// absent is the one readback a proof may carry.
const absent = "verified-absent"

type Service struct{ files repo.Receipt }

func New(files repo.Receipt) *Service { return &Service{files: files} }

type ReadQuery struct{}

// ReadResult has no receipt when there is none. A file that cannot be read is
// an error, never an absent receipt.
type ReadResult struct{ Receipt *domain.Receipt }

func (s *Service) Read(context.Context, ReadQuery) (*ReadResult, error) {
	value, err := s.files.Read()
	if err != nil {
		return nil, domain.Refused(err)
	}
	return &ReadResult{Receipt: value}, nil
}

type CheckQuery struct{ Expectation domain.Expectation }

// CheckResult attaches a connector only when Present and the verdict is
// Attached.
type CheckResult struct {
	Present bool
	Verdict domain.Verdict
}

// Check reads the receipt afresh and judges it.
func (s *Service) Check(ctx context.Context, query CheckQuery) (*CheckResult, error) {
	read, err := s.Read(ctx, ReadQuery{})
	if err != nil {
		return nil, err
	}
	if read.Receipt == nil {
		return &CheckResult{}, nil
	}
	return &CheckResult{Present: true, Verdict: read.Receipt.Judge(query.Expectation)}, nil
}

type ClearCommand struct{}

type ClearResult struct{}

// Clear removes the receipt of an earlier runtime, readable or not.
func (s *Service) Clear(context.Context, ClearCommand) (*ClearResult, error) {
	if err := s.files.Clear(); err != nil {
		return nil, domain.Refused(err)
	}
	return &ClearResult{}, nil
}

type ConfirmCommand struct{ ParentOperationID, EffectID string }

type ConfirmResult struct{ Proof domain.Proof }

// Confirm clears the receipt once and proves in the directory it holds that
// none is left. A receipt it cannot read stays and refuses; after the removal
// nothing short of the whole proof counts.
func (s *Service) Confirm(_ context.Context, cmd ConfirmCommand) (*ConfirmResult, error) {
	if !domain.Cleanup(cmd.ParentOperationID, cmd.EffectID) {
		return nil, domain.ErrCleanup
	}
	root, err := s.files.Hold()
	if err != nil {
		return nil, domain.Refused(err)
	}
	proof, err := s.confirm(root, cmd)
	// A directory that cannot be closed cleanly leaves the cleanup unproven.
	if failed := root.Release(); failed != nil {
		return nil, domain.Doubtful(errors.Join(err, failed))
	}
	if err != nil {
		return nil, err
	}
	return &ConfirmResult{Proof: proof}, nil
}

// confirm proves the cleanup in the held root.
func (s *Service) confirm(root repo.ReceiptRoot, cmd ConfirmCommand) (domain.Proof, error) {
	none := domain.Proof{}
	if !root.Same() {
		return none, domain.ErrMoved
	}
	prior, err := s.files.Read()
	if err != nil {
		return none, domain.Refused(err)
	}
	if err := s.files.Clear(); err != nil {
		return none, domain.Refused(err)
	}
	for _, step := range []func() error{
		func() error { return s.gone(root) }, root.Sync, func() error { return s.gone(root) },
	} {
		if err := step(); err != nil {
			return none, domain.Doubtful(err)
		}
	}
	proof := domain.Proof{ParentOperationID: cmd.ParentOperationID, EffectID: cmd.EffectID, Readback: absent}
	proof.RootDevice, proof.RootInode = root.Identity()
	sealed, err := s.files.Seal(proof, prior)
	if err != nil {
		return none, domain.Doubtful(err)
	}
	return sealed, nil
}

// gone holds that the held root is still the named one and has no receipt.
func (s *Service) gone(root repo.ReceiptRoot) error {
	if !root.Same() {
		return domain.ErrMoved
	}
	value, err := s.files.Read()
	if err == nil && value != nil {
		err = domain.ErrMoved
	}
	return err
}
