package relay

import (
	"context"
	"fmt"
	"math"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// bind records Computer membership for an ALREADY admitted Chat owner. It never
// calls Chat admission or invents a participant from tool arguments. This first
// attachment is one-shot and requires an inactive known publication. The
// returned route is retained for this exact live turn. A later call may select a
// bounded lease on it; it must not repeat this attachment or renew a previous
// read after uncertainty. Existing historical participants do not authorize a
// new attachment or restoration of the Chat owner.
//
// The intent is selected here: a retained read route is never replaced with a
// wider route when a later tool asks to write.
func (s *Service) bind(ctx context.Context, operation string, binding peer.IntentBinding, current peer.RelayAdmission, workspaces []string, write bool) (capability.RelayRoute, error) {
	if ctx == nil || ctx.Err() != nil {
		return nil, s.deps.Unavailable()
	}
	identity := s.deps.Identity()
	if binding.ProfileID != identity.ProfileID || binding.BackendGeneration != identity.BackendGeneration || binding.OwnerID != identity.OwnerID {
		return nil, s.deps.Unavailable()
	}
	s.deps.Effects.Lock()
	defer s.deps.Effects.Unlock()
	if s.deps.Root.Retiring() || current == nil {
		return nil, s.deps.Unavailable()
	}
	if err := current.Check(ctx, binding); err != nil {
		return nil, err
	}
	s.deps.State.Lock()
	publication, approval, known := s.deps.Root.Known()
	unknown := s.deps.Root.Unknown()
	s.deps.State.Unlock()
	if unknown || !known {
		return nil, s.deps.Unavailable()
	}
	fence, err := strconv.ParseUint(publication.Fence, 10, 64)
	if err != nil || !s.deps.Root.Inactive(fence) {
		return nil, s.deps.Unavailable()
	}
	revision, err := strconv.ParseUint(publication.StoreRevision, 10, 64)
	if err != nil || revision == math.MaxUint64 {
		return nil, s.deps.Unavailable()
	}
	policy, ownership, err := s.policy(approval, workspaces, write)
	if err != nil {
		return nil, err
	}
	before, err := s.deps.Store.Status(ctx)
	if err != nil || !before.ApprovalPresent || before.Revision != revision || before.Generation != approval.Generation {
		return nil, s.deps.Unavailable()
	}
	authorityID, err := s.deps.NewID()
	if err != nil {
		return nil, err
	}
	input := authority.Admission{Identity: authority.Identity{OwnerID: binding.OwnerID, SessionID: binding.SessionID, TaskID: binding.TaskID, TaskEpoch: binding.TaskEpoch}, AuthorityID: authorityID, ComputerID: identity.ComputerID, ComputerGeneration: approval.Generation, Policy: policy}
	grant, err := authority.Derive(approval, input, s.deps.Clock().Now())
	if err != nil {
		return nil, err
	}
	membership := authority.ParticipantAdmission{ParticipantID: binding.ParticipantID, Role: authority.Main, MutationOwnership: ownership}
	expected, err := authority.Create(*grant, membership)
	if err != nil {
		return nil, err
	}
	if err = current.Check(ctx, binding); err != nil {
		return nil, err
	}
	if !s.deps.Root.Inactive(fence) || s.deps.Root.Withdrawing() {
		return nil, s.deps.Unavailable()
	}
	if err = s.deps.Claim(operation); err != nil {
		return nil, err
	}
	participant, err := s.deps.Store.Admit(ctx, revision, input, membership)
	if err != nil {
		if s.deps.Store.OutcomeUnknown(err) {
			s.deps.Root.Poison()
		}
		return nil, err
	}
	// From here the Store holds the membership: every failure is unknown.
	fail := func() (capability.RelayRoute, error) {
		s.deps.Root.Poison()
		return nil, fmt.Errorf("COMPUTER_ADMISSION_UNKNOWN")
	}
	if participant == nil || !s.deps.Same(*participant, *expected) || ctx.Err() != nil {
		return fail()
	}
	// AuthorityID is fresh for this original attachment, so a known success must
	// be its one insertion. Exact-existing admission is not this recovery route.
	after, err := s.deps.Store.Status(ctx)
	if err != nil || !after.ApprovalPresent || after.Revision != revision+1 || after.Generation != approval.Generation {
		return fail()
	}
	if err = current.Check(ctx, binding); err != nil {
		return fail()
	}
	guard, err := current.Guard()
	if err != nil {
		return fail()
	}
	route, err := s.deps.Routes(s.deps.Root.Admission(fence, guard), *participant, approval)
	if err != nil {
		return fail()
	}
	if err = s.deps.Root.Activate(fence); err != nil || ctx.Err() != nil {
		return fail()
	}
	return route, nil
}
