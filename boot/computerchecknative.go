package boot

import (
	"context"

	"github.com/legrch/farol/modules/computer/app/port"
	connectorsvc "github.com/legrch/farol/modules/computer/app/services/connector"
	"github.com/legrch/farol/modules/computer/app/services/session"
	check "github.com/legrch/farol/modules/computer/domain/connector"
)

// CurrentConnectionCheck is a fresh Go verification-owner observation. It
// provides only matching runtime/proof values; cached Settings/renderer state
// cannot mint an already-verified Go challenge receipt.
func (s *computerConnector) CurrentConnectionCheck(ctx context.Context) (connectorsvc.ConnectionCheckBinding, error) {
	out, err := s.session.CurrentCheck(ctx, session.CurrentCheckQuery{})
	if err != nil {
		return connectorsvc.ConnectionCheckBinding{}, err
	}
	b := out.Binding
	return connectorsvc.ConnectionCheckBinding{BuildID: b.BuildID, BackendGeneration: b.BackendGeneration, RuntimeID: b.RuntimeID,
		ConnectorGeneration: b.ConnectorGeneration, ComputerGeneration: out.ComputerGeneration, ChallengeDigest: out.ChallengeDigest,
		ProofDigest: out.ProofDigest, ProofWorkspaceID: out.ProofWorkspaceID, ProofCurrent: out.ProofCurrent}, nil
}

// ArmOriginalStatusCheck is invoked once per owner check, after the *existing
// protected* Access Store confirmed that check's original dispatch intent.
func (s *computerConnector) ArmOriginalStatusCheck(ctx context.Context, parentID, checkID string, scope check.Scope) error {
	_, err := s.session.ArmCheck(ctx, session.ArmCheckCommand{ParentID: parentID, CheckID: checkID, Scope: scope})
	return err
}

// RecordOriginalStatusSend is invoked only after the Access Store durably
// recorded that the browser clicked Send for this exact armed status check.
func (s *computerConnector) RecordOriginalStatusSend(ctx context.Context, parentID string, scope check.Scope) error {
	_, err := s.session.RecordCheckSend(ctx, session.RecordCheckSendCommand{ParentID: parentID, Scope: scope})
	return err
}

// ConfirmOriginalConnectionCheck supplies the sole positive Go-side receipt.
func (s *computerConnector) ConfirmOriginalConnectionCheck(ctx context.Context, parentID string, scope check.Scope) (string, error) {
	out, err := s.session.ConfirmCheck(ctx, session.ConfirmCheckQuery{ParentID: parentID, Scope: scope})
	if err != nil {
		return "", err
	}
	return out.Digest, nil
}

// Trusted application-owner callback only, after VERIFIED was durably published.
func (s *computerConnector) RetireOriginalConnectionCheck(ctx context.Context, parentID string, scope check.Scope) error {
	_, err := s.session.RetireCheck(ctx, session.RetireCheckCommand{ParentID: parentID, Scope: scope})
	return err
}

// Check ports the session service calls.
func (s *computerConnector) ApprovalGeneration(ctx context.Context) (uint64, bool, error) {
	status, err := s.root.store.Status(ctx)
	return status.Generation, status.ApprovalPresent, err
}
func (s *computerConnector) VerificationOwner(parts *connectorParts) port.VerificationOwner {
	if parts == nil || parts.owner == nil {
		return nil
	}
	return parts.owner
}
