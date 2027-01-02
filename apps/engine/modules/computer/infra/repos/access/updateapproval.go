package access

import (
	"context"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/fault"
)

// These methods are a trusted composition seam, not wire methods. Approval
// input comes only from current owner consent; task/participant input comes from
// the trusted admission owner. A caller body cannot supply either proof.
func (s *Repo) UpdateApproval(ctx context.Context, p repoport.ApprovalParams) error {
	return s.updateApproval(ctx, p.Revision, p.Approval, nil)
}

// UpdateApprovalWithPublication keeps the same Store CAS and policy checks.
// Trusted composition holds current consent around one final snapshot rename;
// staging, durability and readback stay outside those authority gates. The
// callback is synchronous, calls publish exactly once only if current, and must
// not reenter Store. No wire request can supply this guard.
func (s *Repo) UpdateApprovalWithPublication(ctx context.Context, params repoport.UpdateApprovalWithPublicationParams) error {
	p := params.Approval
	withPublication := params.Publish

	if withPublication == nil {
		return fault.Unavailable()
	}
	return s.updateApproval(ctx, p.Revision, p.Approval, withPublication)
}
