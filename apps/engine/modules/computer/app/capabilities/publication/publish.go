package publication

import (
	"context"
	"math"
	"strconv"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
)

var _ capabilityport.DocumentPublication = (*Capability)(nil)

// Publish writes one approval to the Store, installs its record at the fence
// revision it started from and answers the acknowledged receipt identity. It
// claims operation once. Prepare runs under the effects gate, after retirement
// and context checks and before reading the fence; its error is returned
// unchanged. Every refusal before the claim leaves the
// Store, the claim set and the record untouched: a retiring root, an ended
// context, a Prepare refusal, an unparsable fence or revision, a fence that
// is not withdrawn at that revision, and a republication of the current
// fence. After the claim, a Store refusal returns as is and poisons the root
// only when its outcome is unknown; an unconfirmed Store state or a receipt
// digest failure poisons it. A known effect that crossed a withdrawal leaves
// the root unknown and installs nothing.
func (s *Capability) Publish(ctx context.Context, params capabilityport.DocumentPublishParams) (identity.Publication, error) {
	operation := params.Operation
	prepare := params.Prepare

	s.effects.Lock()
	defer s.effects.Unlock()
	if s.retiring || ctx == nil || ctx.Err() != nil || prepare == nil {
		return identity.Publication{}, s.unavailable()
	}
	in, err := prepare(ctx)
	if err != nil {
		return identity.Publication{}, err
	}
	if in == nil {
		return identity.Publication{}, s.unavailable()
	}
	fence, err := strconv.ParseUint(in.Fence, 10, 64)
	if err != nil {
		return identity.Publication{}, err
	}
	revision, err := strconv.ParseUint(in.ExpectedRevision, 10, 64)
	if err != nil {
		return identity.Publication{}, err
	}
	if !s.Inactive(fence) {
		return identity.Publication{}, s.unavailable()
	}
	s.state.Lock()
	republished := s.known != nil && s.known.Publication.Fence == in.Fence
	s.state.Unlock()
	if republished {
		return identity.Publication{}, s.unavailable()
	}
	// Preparation can wait on other owners: an ended context spends no claim.
	if ctx.Err() != nil {
		return identity.Publication{}, s.unavailable()
	}
	if err := s.claims(operation); err != nil {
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
	status, err := s.store.Status(ctx)
	if err != nil || revision == math.MaxUint64 || status.Revision != revision+1 || status.Generation != approval.Generation || !status.ApprovalPresent || ctx.Err() != nil {
		s.poison()
		return identity.Publication{}, s.publicationUnknown()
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
		return identity.Publication{}, s.publicationUnknown()
	}
	return named, nil
}

// published ends the bar for a publication that started after it. The caller
// holds the fence and state gates.
func (s *Capability) published(fence uint64) {
	s.activation.Published(fence)
	s.admissionBarred = s.activation.Withdrawing
}
