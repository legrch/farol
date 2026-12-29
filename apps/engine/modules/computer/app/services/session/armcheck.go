package session

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// ArmCheckCommand arms the current slot for one original check after the
// existing protected Access Store confirmed its dispatch intent.
type ArmCheckCommand struct {
	ParentID string
	CheckID  string
	Scope    connector.Scope
}

// ArmCheckResult reports an armed slot.
type ArmCheckResult struct{}

// ArmCheck binds the current slot to one owner check. A Status check
// replaces any earlier expectation with its check ID, unacknowledged and
// unsent; a newer check re-arms the slot, because the Store has already
// settled an earlier one that never confirmed. A Bootstrap check has no
// status nonce and clears the expectation. Both bind the parent, which the
// socket cannot choose by making a status read.
func (s *Service[A]) ArmCheck(ctx context.Context, cmd ArmCheckCommand) (*ArmCheckResult, error) {
	scope := cmd.Scope
	if !connector.ValidScope(scope) || scope.DocumentDigest == "" || cmd.ParentID == "" {
		return nil, s.unavailable()
	}
	if err := s.enter(ctx); err != nil {
		return nil, err
	}
	defer s.admission.Leave()
	// The Store is read before the slot is checked.
	generation, ok := s.approvalGeneration(ctx)
	if !ok || generation != scope.ComputerGeneration {
		return nil, s.unavailable()
	}
	slot := s.current
	owner := s.verificationOwner(slot)
	if slot == nil || slot.closing || slot.startupUncertain || owner == nil ||
		slot.checkParentID == cmd.ParentID || scope.CheckID != cmd.CheckID ||
		scope.ChallengeDigest != slot.challengeDigest || !scope.SameEndpoint(slot.opened.Endpoint.Binding) {
		return nil, s.unavailable()
	}
	proof, err := owner.CurrentVerification(ctx)
	if err != nil {
		// The owner's own failure, unmapped, as for CurrentCheck.
		return nil, err
	}
	switch scope.Mode {
	case connector.Status:
		if proof == nil || cmd.CheckID == "" || scope.AttachmentDigest == "" {
			return nil, s.unavailable()
		}
		digest, ok := s.proofDigest(proof)
		if !ok || digest != scope.AttachmentDigest || !proof.Answers(scope) {
			return nil, s.unavailable()
		}
		slot.armStatusCheck(cmd.CheckID)
	case connector.Bootstrap:
		if proof != nil || cmd.CheckID != "" || scope.Challenge == "" {
			return nil, s.unavailable()
		}
		slot.armStatusCheck("")
	default:
		return nil, s.unavailable()
	}
	slot.checkParentID, slot.checkScope = cmd.ParentID, scope
	return &ArmCheckResult{}, nil
}

// armStatusCheck expects checkID, none when empty, unacknowledged and with
// no recorded Send.
func (s *Slot[A]) armStatusCheck(checkID string) {
	s.expectedStatusCheckID = checkID
	s.statusCheckID = ""
	s.statusSendRecorded = false
}
