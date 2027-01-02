package publication

import (
	"context"
	"math"
	"strconv"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

var _ capabilityport.DocumentPublication = (*Capability)(nil)

// Publish prepares and checks the fence under the effects gate. It reads
// the Store revision there because a participant can leave after withdrawal.
// A refusal before the claim spends no operation. An unknown write or an
// unconfirmed receipt poisons the root and prevents another attempt.
func (s *Capability) Publish(ctx context.Context, params capabilityport.DocumentPublishParams) (identity.Publication, error) {
	operation := params.Operation
	prepare := params.Prepare

	s.effects.Lock()
	defer s.effects.Unlock()
	if s.retiring || ctx == nil || ctx.Err() != nil || prepare == nil {
		return identity.Publication{}, workspace.Unavailable()
	}
	in, err := prepare(ctx)
	if err != nil {
		return identity.Publication{}, err
	}
	if in == nil {
		return identity.Publication{}, workspace.Unavailable()
	}
	fence, err := strconv.ParseUint(in.Fence, 10, 64)
	if err != nil {
		return identity.Publication{}, err
	}
	if !s.Inactive(fence) {
		return identity.Publication{}, workspace.Unavailable()
	}
	s.state.Lock()
	republished := s.known != nil && s.known.Publication.Fence == in.Fence
	s.state.Unlock()
	if republished {
		return identity.Publication{}, workspace.Unavailable()
	}
	// Preparation can wait on other owners: an ended context spends no claim.
	if ctx.Err() != nil {
		return identity.Publication{}, workspace.Unavailable()
	}
	before, err := s.store.ReadApprovalStatus(ctx)
	if err != nil {
		return identity.Publication{}, err
	}
	revision := before.Revision
	if revision == math.MaxUint64 || ctx.Err() != nil {
		return identity.Publication{}, workspace.Unavailable()
	}
	if err := s.claims.Consume(operation); err != nil {
		return identity.Publication{}, err
	}
	approval := in.Approval
	if err := s.store.UpdateApproval(ctx, repoport.ApprovalParams{
		Revision: revision,
		Approval: approval,
	}); err != nil {
		if s.store.OutcomeUnknown(err) {
			s.poison()
		}
		return identity.Publication{}, err
	}
	status, err := s.store.ReadApprovalStatus(ctx)
	if err != nil || status.Revision != revision+1 || status.Generation != approval.Generation || !status.ApprovalPresent || ctx.Err() != nil {
		s.poison()
		return identity.Publication{}, publication.Unknown()
	}
	digest, err := s.codec.ApprovalDigest(approval)
	if err != nil {
		s.poison()
		return identity.Publication{}, err
	}
	named := identity.Publication{
		Fence:              in.Fence,
		StoreRevision:      strconv.FormatUint(status.Revision, 10),
		SettingsRevision:   in.SettingsRevision,
		Generation:         strconv.FormatUint(approval.Generation, 10),
		ApprovalDigest:     digest,
		PublishOperationID: operation,
	}
	known := &publication.Known{
		Publication: named,
		Approval:    approval.Clone(),
		Task:        in.Task,
		Renewable:   in.Renewable,
	}
	if err := s.commit(fence, false, func() { s.known = known; s.published(fence) }); err != nil {
		return identity.Publication{}, publication.Unknown()
	}
	return named, nil
}

// published ends the bar for a publication that started after it. The caller
// holds the fence and state gates.
func (s *Capability) published(fence uint64) {
	s.activation.Published(fence)
	s.admissionBarred = s.activation.Withdrawing
}
