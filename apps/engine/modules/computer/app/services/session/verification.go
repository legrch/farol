package session

import (
	"context"
	"crypto/sha256"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// ObserveVerificationQuery observes the current slot's verification state.
// Slot is the connector socket's own slot; it is nil for the trusted host
// observation, which observes whatever slot is current. Binding must equal
// the slot's binding. A public MCP status call may carry the original
// bounded CheckID; the socket can observe but never choose or replace the
// Go-owned expectation.
type ObserveVerificationQuery struct {
	Slot    SlotHandle
	Binding connector.Binding
	CheckID *string
}

// ObserveVerificationResult is the disclosed state the slot's edge built and
// the check ID the observation reports, nil when none.
type ObserveVerificationResult struct {
	Disclosure client.VerificationDisclosure
	CheckID    *string
}

// ObserveVerification discloses the current slot's verification under one
// catalogue lease and, only after a successful disclosure, applies the
// status acknowledgement rule: the slot's own socket may acknowledge its
// armed check, the host observation never does.
func (s *Service[A]) ObserveVerification(ctx context.Context, q ObserveVerificationQuery) (*ObserveVerificationResult, error) {
	if err := s.enter(ctx); err != nil {
		return nil, err
	}
	defer s.admission.Leave()
	slot := s.current
	// A present current slot is compared with the handle by identity: a
	// socket stays bound to the slot that published it.
	if slot == nil || q.Slot != nil && SlotHandle(slot) != q.Slot || slot.closing || slot.startupUncertain ||
		q.Binding != slot.opened.Endpoint.Binding || s.verifier == nil {
		return nil, s.unavailable()
	}
	lease, err := s.verifier.AdmitVerification(ctx, slot.attachment, true)
	if err != nil {
		return nil, err
	}
	disclosure, err := s.verifier.Disclose(ctx, slot.attachment, lease, slot.opened.Endpoint.Binding, slot.opened.Execution)
	if err != nil {
		return nil, err
	}
	acknowledge, echo := connector.ObserveStatus(slot.expectedStatusCheckID, slot.statusCheckID, slot.statusSendRecorded, q.Slot != nil, q.CheckID)
	if acknowledge {
		slot.statusCheckID = slot.expectedStatusCheckID
	}
	return &ObserveVerificationResult{Disclosure: disclosure, CheckID: echo}, nil
}

// VerifyCommand runs the slot's one original verification. Slot is the
// connector socket's own slot. Catalogue selects the explicitly empty
// catalogue instead of the workspace WorkspaceID. Challenge is the visible
// challenge whose digest the slot's owner was constructed with.
type VerifyCommand struct {
	Slot        SlotHandle
	Catalogue   bool
	Challenge   string
	WorkspaceID string
	CallID      string
}

// VerifyResult is the disclosed state the slot's edge built.
type VerifyResult struct {
	Disclosure client.VerificationDisclosure
}

// Verify proves the slot once: it renews the approval, preflights the
// challenge, reserves the owner's only attempt, admits one lease, runs the
// one inspection, records the proof and discloses it, all under the
// admission. A repeated verification of the same challenge, kind and
// workspace discloses the retained proof without a new inspection; a
// different one is refused. A failed or uncertain inspection keeps the
// attempt reserved and is never repeated.
func (s *Service[A]) Verify(ctx context.Context, cmd VerifyCommand) (*VerifyResult, error) {
	if err := s.enter(ctx); err != nil {
		return nil, err
	}
	defer s.admission.Leave()
	slot := s.current
	if slot == nil || cmd.Slot == nil || SlotHandle(slot) != cmd.Slot || slot.closing || slot.startupUncertain || s.verifier == nil {
		return nil, s.unavailable()
	}
	digest := sha256.Sum256([]byte(cmd.Challenge))
	// The approval is renewed here and again by the lease admission below:
	// two renewals per verification.
	if err := s.verifier.RefreshSlotApproval(ctx, slot.attachment); err != nil {
		return nil, err
	}
	owner := s.verifier.VerificationOwner(slot.attachment)
	if owner == nil {
		return nil, s.unavailable()
	}
	if err := owner.CheckVerificationChallenge(ctx, digest); err != nil {
		return nil, err
	}
	previous, err := owner.CurrentVerification(ctx)
	if err != nil {
		return nil, err
	}
	if previous == nil {
		if cmd.Catalogue {
			err = owner.BeginCatalogueVerification(ctx, digest, cmd.CallID)
		} else {
			err = owner.BeginVerification(ctx, digest, cmd.WorkspaceID, cmd.CallID)
		}
		if err != nil {
			return nil, err
		}
	}
	lease, err := s.verifier.AdmitVerification(ctx, slot.attachment, cmd.Catalogue)
	if err != nil {
		return nil, err
	}
	if previous != nil {
		if previous.Catalogue != cmd.Catalogue || previous.WorkspaceID != cmd.WorkspaceID || previous.ChallengeDigest != digest {
			return nil, s.unavailable()
		}
		return s.disclose(ctx, slot, lease)
	}
	inspected, err := s.verifier.InspectVerification(ctx, slot.attachment, lease, capability.VerificationInspection{Execution: slot.opened.Execution,
		WorkspaceID: cmd.WorkspaceID, CallID: cmd.CallID, Catalogue: cmd.Catalogue})
	if err != nil {
		return nil, err
	}
	observed := capability.ConnectorVerification{Host: slot.host, Binding: lease.Binding(), ChallengeDigest: digest, CallID: inspected.CallID, Catalogue: cmd.Catalogue}
	if !cmd.Catalogue {
		observed.WorkspaceID = inspected.WorkspaceID
	}
	if err = owner.RecordVerification(ctx, digest, observed); err != nil {
		return nil, err
	}
	return s.disclose(ctx, slot, lease)
}

// disclose has the slot's edge build and disclose its verification state
// under lease.
func (s *Service[A]) disclose(ctx context.Context, slot *Slot[A], lease capability.VerificationLease) (*VerifyResult, error) {
	disclosure, err := s.verifier.Disclose(ctx, slot.attachment, lease, slot.opened.Endpoint.Binding, slot.opened.Execution)
	if err != nil {
		return nil, err
	}
	return &VerifyResult{Disclosure: disclosure}, nil
}
