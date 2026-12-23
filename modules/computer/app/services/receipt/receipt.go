// Package receipt is what is asked of the connector verification receipt: to read
// it, to say whether it answers the running connector's challenge, and to clear
// it, with a proof that none is left where one is wanted.
package receipt

import (
	"context"

	"github.com/legrch/farol/modules/computer/app/ports/repo"
	domain "github.com/legrch/farol/modules/computer/domain/receipt"
)

// absent is the one readback a proof may carry.
const absent = "verified-absent"

type Service struct{ files repo.VerificationReceipt }

func New(files repo.VerificationReceipt) *Service { return &Service{files: files} }

type ReadQuery struct{}

// ReadResult has no receipt when there is none. A file that cannot be read is
// an error, never an absent receipt.
type ReadResult struct{ Receipt *domain.Receipt }

func (s *Service) Read(context.Context, ReadQuery) (*ReadResult, error) {
	value, err := s.files.Read()
	if err != nil {
		return nil, err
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
func (s *Service) Clear(ctx context.Context, _ ClearCommand) (*ClearResult, error) {
	if err := s.files.Clear(ctx); err != nil {
		return nil, err
	}
	return &ClearResult{}, nil
}

type ConfirmCommand struct{ ParentOperationID, EffectID string }

type ConfirmResult struct{ Proof domain.Proof }

// Confirm removes the receipt once and answers the proof that none is left. Its
// digest is the one a drain records for the same removal.
func (s *Service) Confirm(ctx context.Context, cmd ConfirmCommand) (*ConfirmResult, error) {
	removal, err := s.files.Remove(ctx, cmd.ParentOperationID, cmd.EffectID)
	if err != nil {
		return nil, err
	}
	return &ConfirmResult{Proof: domain.Proof{
		ParentOperationID: removal.ParentOperationID, EffectID: removal.EffectID,
		RootDevice: removal.RootDevice, RootInode: removal.RootInode,
		PriorReceiptDigest: removal.Prior, Readback: absent, Digest: removal.Digest(),
	}}, nil
}
