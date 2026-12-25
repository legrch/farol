package connector

import (
	"context"

	connectorsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// CheckSessions is the session service's side of the connection check.
type CheckSessions interface {
	CurrentCheck(context.Context, session.CurrentCheckQuery) (*session.CurrentCheckResult, error)
	ArmCheck(context.Context, session.ArmCheckCommand) (*session.ArmCheckResult, error)
	RecordCheckSend(context.Context, session.RecordCheckSendCommand) (*session.RecordCheckSendResult, error)
	ConfirmCheck(context.Context, session.ConfirmCheckQuery) (*session.ConfirmCheckResult, error)
	RetireCheck(context.Context, session.RetireCheckCommand) (*session.RetireCheckResult, error)
}

// Checks is the connector's evidence for the connection check owner.
type Checks struct{ Sessions CheckSessions }

// CurrentConnectionCheck is a fresh Go verification-owner observation. It
// provides only matching runtime/proof values; cached Settings/renderer state
// cannot mint an already-verified Go challenge receipt.
func (c Checks) CurrentConnectionCheck(ctx context.Context) (connectorsvc.ConnectionCheckBinding, error) {
	out, err := c.Sessions.CurrentCheck(ctx, session.CurrentCheckQuery{})
	if err != nil {
		return connectorsvc.ConnectionCheckBinding{}, err
	}
	b := out.Binding
	return connectorsvc.ConnectionCheckBinding{BuildID: b.BuildID, BackendGeneration: b.BackendGeneration, RuntimeID: b.RuntimeID,
		ConnectorGeneration: b.ConnectorGeneration, ComputerGeneration: out.ComputerGeneration, ChallengeDigest: out.ChallengeDigest,
		ProofDigest: out.ProofDigest, ProofWorkspaceID: out.ProofWorkspaceID, ProofCurrent: out.ProofCurrent,
		ProofUnconfirmed: out.ProofUnconfirmed}, nil
}

// ArmOriginalStatusCheck is invoked once per owner check, after the *existing
// protected* Access Store confirmed that check's original dispatch intent.
func (c Checks) ArmOriginalStatusCheck(ctx context.Context, parentID, checkID string, scope domain.Scope) error {
	_, err := c.Sessions.ArmCheck(ctx, session.ArmCheckCommand{ParentID: parentID, CheckID: checkID, Scope: scope})
	return err
}

// RecordOriginalStatusSend is invoked only after the Access Store durably
// recorded that the browser clicked Send for this exact armed status check.
func (c Checks) RecordOriginalStatusSend(ctx context.Context, parentID string, scope domain.Scope) error {
	_, err := c.Sessions.RecordCheckSend(ctx, session.RecordCheckSendCommand{ParentID: parentID, Scope: scope})
	return err
}

// ConfirmOriginalConnectionCheck supplies the sole positive Go-side receipt.
func (c Checks) ConfirmOriginalConnectionCheck(ctx context.Context, parentID string, scope domain.Scope) (string, error) {
	out, err := c.Sessions.ConfirmCheck(ctx, session.ConfirmCheckQuery{ParentID: parentID, Scope: scope})
	if err != nil {
		return "", err
	}
	return out.Digest, nil
}

// RetireOriginalConnectionCheck is the trusted application owner's callback
// only, after VERIFIED was durably published.
func (c Checks) RetireOriginalConnectionCheck(ctx context.Context, parentID string, scope domain.Scope) error {
	_, err := c.Sessions.RetireCheck(ctx, session.RetireCheckCommand{ParentID: parentID, Scope: scope})
	return err
}
