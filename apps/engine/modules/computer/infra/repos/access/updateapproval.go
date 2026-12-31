package access

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// These methods are a trusted composition seam, not wire methods. Approval
// input comes only from current owner consent; task/participant input comes from
// the trusted admission owner. A caller body cannot supply either proof.
func (s *Repo) UpdateApproval(ctx context.Context, revision uint64, value authority.Approval) error {
	return s.updateApproval(ctx, revision, value, nil)
}

// UpdateApprovalWithPublication keeps the same Store CAS and policy checks.
// Trusted composition holds current consent around one final snapshot rename;
// staging, durability and readback stay outside those authority gates. The
// callback is synchronous, calls publish exactly once only if current, and must
// not reenter Store. No wire request can supply this guard.
func (s *Repo) UpdateApprovalWithPublication(ctx context.Context, revision uint64, value authority.Approval, withPublication func(func() error) error) error {
	if withPublication == nil {
		return unavailable()
	}
	return s.updateApproval(ctx, revision, value, withPublication)
}
