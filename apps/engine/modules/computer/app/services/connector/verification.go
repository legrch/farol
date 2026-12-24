package connector

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// A nil attempt means never attempted. Once reserved, a nil observation means
// pending, failed or outcome-unknown; none permits another verification operation.
type verificationAttempt struct {
	workspaceID, callID string
	observation         *capability.ConnectorVerification
	catalogue           bool
}

// withVerificationCurrent reads the sole access journal before entering the
// retained owner and host gates: AccessSnapshot -> owner -> guard. Callers must
// not already hold any of those gates. Current time-only approval may authorize
// a new verification or observation; the launch seal and one-shot attempt remain
// unchanged. Root still owns the original operation's fixed disclosure lease.
func (s *Service) withVerificationCurrent(ctx context.Context, inspect func(*peer.TaskBinding) error) error {
	if s == nil || ctx == nil || inspect == nil {
		return failure()
	}
	if ctx.Err() != nil {
		return authority.Fail("WORKSPACE_REQUEST_CANCELLED", "native-workspace")
	}
	// Zero challenge is unsupported, including existing source fixtures. It
	// cannot expose proof or reserve an attempt and needs no journal observation.
	if s.launch.VerificationChallenge == ([32]byte{}) {
		return s.withCurrent(ctx, inspect)
	}
	calls := 0
	var result error
	err := s.journal.WithSnapshot(ctx, s.ceiling.Participant.ParticipantID, func(snapshot port.AccessSnapshot) (callbackErr error) {
		defer func() { result = callbackErr }()
		calls++
		if calls != 1 {
			return failure()
		}
		return s.withCurrent(ctx, func(binding *peer.TaskBinding) error {
			if binding == nil {
				return inspect(nil)
			}
			if snapshot.Participant == nil || !authority.SameParticipantCeiling(*snapshot.Participant, s.ceiling.Participant) {
				return authority.Fail("AUTHORITY_TASK_MISMATCH", "connector-owner")
			}
			if snapshot.Approval == nil || !authority.SameApprovalPolicy(*snapshot.Approval, s.ceiling.Approval) {
				return authority.Fail("AUTHORITY_COMPUTER_MISMATCH", "connector-owner")
			}
			now, expiry := s.clock.Now(), snapshot.Approval.ExpiresAt
			if now.UnixMilli() <= 0 || now.UnixMilli() > 9007199254740991 ||
				expiry.UnixMilli() <= 0 || expiry.UnixMilli() > 9007199254740991 ||
				!expiry.Equal(time.UnixMilli(expiry.UnixMilli())) || !now.Before(expiry) {
				return authority.Fail("AUTHORITY_EXPIRED", "connector-owner")
			}
			if ctx.Err() != nil {
				return authority.Fail("WORKSPACE_REQUEST_CANCELLED", "native-workspace")
			}
			return inspect(binding)
		})
	})
	if err != nil {
		return classify(err)
	}
	if calls != 1 {
		return failure()
	}
	return result
}

// CheckVerificationChallengeQuery carries the digest the root computed.
type CheckVerificationChallengeQuery struct{ Digest [32]byte }

// CheckVerificationChallengeResult is empty: the check passed.
type CheckVerificationChallengeResult struct{}

// CheckVerificationChallenge is the current-journal preflight before verification.
// It validates the exact current owner, sealed policy and constructor challenge. It
// neither reserves an attempt nor grants authority to skip Begin or disclosure.
func (s *Service) CheckVerificationChallenge(ctx context.Context, query CheckVerificationChallengeQuery) (*CheckVerificationChallengeResult, error) {
	err := s.withVerificationCurrent(ctx, func(binding *peer.TaskBinding) error {
		if binding == nil || s.launch.VerificationChallenge == ([32]byte{}) || query.Digest != s.launch.VerificationChallenge {
			return failure()
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &CheckVerificationChallengeResult{}, nil
}

// BeginVerificationCommand is the one workspace attempt of this owner.
type BeginVerificationCommand struct {
	Digest              [32]byte
	WorkspaceID, CallID string
}

// BeginVerificationResult is empty: the attempt is reserved.
type BeginVerificationResult struct{}

// BeginVerification reserves this owner's only attempt before root admits or
// dispatches List. Invalid challenge, scope or IDs do not consume the attempt.
// After reservation, even failed or uncertain IO stays fenced: no reset or replay.
func (s *Service) BeginVerification(ctx context.Context, cmd BeginVerificationCommand) (*BeginVerificationResult, error) {
	if err := s.beginVerification(ctx, cmd.Digest, cmd.WorkspaceID, cmd.CallID, false); err != nil {
		return nil, err
	}
	return &BeginVerificationResult{}, nil
}

// BeginCatalogueVerificationCommand is the one attempt over an explicitly
// empty approval.
type BeginCatalogueVerificationCommand struct {
	Digest [32]byte
	CallID string
}

// BeginCatalogueVerificationResult is empty: the attempt is reserved.
type BeginCatalogueVerificationResult struct{}

// BeginCatalogueVerification reserves the same single attempt for an explicitly
// empty approval. It must not be used as a fallback after a failed workspace test.
func (s *Service) BeginCatalogueVerification(ctx context.Context, cmd BeginCatalogueVerificationCommand) (*BeginCatalogueVerificationResult, error) {
	if err := s.beginVerification(ctx, cmd.Digest, "", cmd.CallID, true); err != nil {
		return nil, err
	}
	return &BeginCatalogueVerificationResult{}, nil
}

func (s *Service) verificationScope(workspaceID string, catalogue bool) bool {
	if catalogue {
		return workspaceID == "" && s.ceiling.Approval.NoAccess() &&
			s.ceiling.Participant.Grant.Policy.NoAccess() && s.ceiling.Participant.MutationOwnership == authority.NoOwnership
	}
	if workspaceID == "" {
		return false
	}
	_, scope := authority.FindScope(s.ceiling.Participant.Grant, workspaceID)
	_, approved := authority.FindApproved(s.ceiling.Approval, workspaceID)
	return scope && approved
}

func (s *Service) beginVerification(ctx context.Context, digest [32]byte, workspaceID, callID string, catalogue bool) error {
	return s.withVerificationCurrent(ctx, func(binding *peer.TaskBinding) error {
		if binding == nil || s.launch.VerificationChallenge == ([32]byte{}) || digest != s.launch.VerificationChallenge || callID == "" || s.verification != nil {
			return failure()
		}
		if !s.verificationScope(workspaceID, catalogue) {
			return failure()
		}
		s.verification = &verificationAttempt{workspaceID: workspaceID, callID: callID, catalogue: catalogue}
		return nil
	})
}

// RecordVerificationCommand is the proof the root observed and the challenge
// digest it computed.
type RecordVerificationCommand struct {
	ChallengeDigest [32]byte
	Observed        capability.ConnectorVerification
}

// RecordVerificationResult is empty: the proof is recorded.
type RecordVerificationResult struct{}

// RecordVerification is trusted-root-only. Root computes the challenge digest
// and calls after Begin and the exact reserved List or empty Catalogue succeeded
// and its disclosure passed. Root must still apply the same lease's final disclosure
// to its response. This method does not execute or replay either operation, hash a
// challenge, publish authority, or create an execution engine. Current read
// authority is checked through the existing journal before recording the proof.
// An exact duplicate only observes the retained value; a different value refuses.
func (s *Service) RecordVerification(ctx context.Context, cmd RecordVerificationCommand) (*RecordVerificationResult, error) {
	observed := cmd.Observed
	err := s.withVerificationCurrent(ctx, func(binding *peer.TaskBinding) error {
		challenge := s.launch.VerificationChallenge
		if binding == nil || challenge == ([32]byte{}) || cmd.ChallengeDigest != challenge || observed.ChallengeDigest != challenge || observed.Host != s.launch.Host || observed.Binding != *binding || s.verification == nil || observed.WorkspaceID != s.verification.workspaceID || observed.CallID != s.verification.callID || observed.EntryCount > 500 {
			return failure()
		}
		if observed.Catalogue != s.verification.catalogue || !s.verificationScope(observed.WorkspaceID, observed.Catalogue) {
			return failure()
		}
		if observed.Catalogue && (observed.EntryCount != 0 || observed.Truncated) {
			return failure()
		}
		if s.verification.observation != nil {
			if *s.verification.observation != observed {
				return failure()
			}
			return nil
		}
		value := observed
		s.verification.observation = &value
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &RecordVerificationResult{}, nil
}

// CurrentVerificationQuery reads the retained proof.
type CurrentVerificationQuery struct{}

// CurrentVerificationResult holds an independent copy of the proof;
// Verification is nil when this owner never attempted or cannot verify.
type CurrentVerificationResult struct {
	Verification *capability.ConnectorVerification
}

// CurrentVerification returns an independent value only under this retained
// owner's current host guard and same-policy current journal approval. Never
// attempted or unsupported is nil. An attempt
// without completed proof is unavailable, including pending and unknown outcomes.
// Current approval expiry, withdrawal or unavailability refuses; the historical
// launch expiry is not this read's authority. No persisted proof cache is loaded.
func (s *Service) CurrentVerification(ctx context.Context, _ CurrentVerificationQuery) (*CurrentVerificationResult, error) {
	var out *capability.ConnectorVerification
	err := s.withVerificationCurrent(ctx, func(binding *peer.TaskBinding) error {
		if binding != nil && s.verification != nil {
			if s.verification.observation == nil {
				return authority.Fail("COMPUTER_CONNECTOR_VERIFICATION_UNCONFIRMED", "connector-owner")
			}
			value := *s.verification.observation
			out = &value
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &CurrentVerificationResult{Verification: out}, nil
}
