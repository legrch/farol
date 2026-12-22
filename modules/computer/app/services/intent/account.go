package intent

import (
	"context"
	"errors"
	"strconv"

	"github.com/legrch/farol/modules/computer/app/ports/peer"
	intentdomain "github.com/legrch/farol/modules/computer/domain/intent"
)

var (
	errAccountUnconfirmed = errors.New("read_intent_account_unconfirmed")
	errRevokeUnconfirmed  = errors.New("read_intent_account_revoke_unconfirmed")
)

// Approval is an explicit owner confirmation of one retained account
// observation, kept exactly as it was sent so that a replay compares exactly.
type Approval struct {
	ConfirmedPrincipalKey             string
	State, Source, PrincipalKey       string
	ObservedAtMillis, ExpiresAtMillis string
}

// Approved is the receipt of an approval. Copying it selects no grant.
type Approved struct{ ApprovalID, PrincipalKey string }

// ApproveCommand approves one account for one preview.
type ApproveCommand struct {
	OperationID string
	Invalid     bool
	Receipt     peer.IntentReceipt
	Approval    Approval
}

// ApproveResult is the approval's receipt.
type ApproveResult struct{ Approved Approved }

// Approve is called only for an explicit owner confirmation; observation alone
// never approves an account. The private grant belongs to the original preview,
// including its exact follow-ups.
func (s *Service) Approve(ctx context.Context, cmd ApproveCommand) (*ApproveResult, error) {
	s.deps.Effects.Lock()
	defer s.deps.Effects.Unlock()
	in := cmd.Approval
	if ctx == nil || ctx.Err() != nil || cmd.Invalid || in.ConfirmedPrincipalKey != in.PrincipalKey {
		return nil, intentdomain.Refusal("read_intent_account_invalid")
	}
	c, err := s.lookup(cmd.Receipt)
	if err != nil {
		return nil, err
	}
	if c.withdrawn || c.accountRevoked {
		return nil, intentdomain.Refusal("read_intent_account_retired")
	}
	if c.accountReceipt != nil {
		if c.accountInput == nil || *c.accountInput != in {
			return nil, intentdomain.Refusal("read_intent_account_conflict")
		}
		return &ApproveResult{Approved: *c.accountReceipt}, nil
	}
	if c.promoted != nil || c.account != nil {
		return nil, intentdomain.Refusal("read_intent_account_already_selected")
	}
	if !s.deps.Root.Active(c.fence) {
		return nil, intentdomain.Refusal("read_intent_authority_withdrawn")
	}
	account, err := c.owner.Account(s.approvals)
	if err != nil {
		return nil, err
	}
	id, err := s.deps.NewID()
	if err != nil {
		return nil, err
	}
	if err = s.deps.Claim(cmd.OperationID); err != nil {
		return nil, err
	}
	observed, _ := strconv.ParseUint(in.ObservedAtMillis, 10, 64)
	expires, _ := strconv.ParseUint(in.ExpiresAtMillis, 10, 64)
	// A known policy refusal precedes grant creation. The claim stays consumed:
	// it does not authorize automatic retry.
	if err = account.Approve(ctx, id, 0, peer.IntentObservation{State: in.State, Source: in.Source, PrincipalKey: in.PrincipalKey, ObservedAtMillis: observed, ExpiresAtMillis: expires}); err != nil {
		return nil, err
	}
	c.account = account
	// A concurrent authority withdrawal remains final. Do not publish a usable
	// receipt or replace the captured grant after a late outcome.
	active := s.deps.Root.Active(c.fence)
	if ctx.Err() != nil || !active {
		s.deps.Root.Poison()
		return nil, errAccountUnconfirmed
	}
	approved := Approved{ApprovalID: id, PrincipalKey: in.ConfirmedPrincipalKey}
	retained := approved
	c.accountInput, c.accountReceipt = &in, &retained
	return &ApproveResult{Approved: approved}, nil
}

// RevokeCommand revokes one preview's approval by its ID.
type RevokeCommand struct {
	OperationID string
	Invalid     bool
	Receipt     peer.IntentReceipt
	ApprovalID  string
}

// RevokeResult reports the known revocation.
type RevokeResult struct{}

// Revoke withdraws the preview's one approval. It consults and refreshes no
// provider and remains available after expiry or promotion.
func (s *Service) Revoke(ctx context.Context, cmd RevokeCommand) (*RevokeResult, error) {
	s.deps.Effects.Lock()
	defer s.deps.Effects.Unlock()
	if ctx == nil || ctx.Err() != nil || cmd.Invalid {
		return nil, intentdomain.Refusal("read_intent_account_invalid")
	}
	c, err := s.lookup(cmd.Receipt)
	if err != nil {
		return nil, err
	}
	if c.account == nil || c.accountReceipt == nil || c.accountReceipt.ApprovalID != cmd.ApprovalID {
		return nil, intentdomain.Refusal("read_intent_account_not_owned")
	}
	if c.accountRevoked {
		return &RevokeResult{}, nil
	}
	if err = s.deps.Claim(cmd.OperationID); err != nil {
		return nil, err
	}
	// The one-shot account owner has exactly one approval: revision 1 to 2.
	revision, err := c.account.Revoke(ctx, 1)
	if err != nil || revision != 2 || ctx.Err() != nil {
		s.deps.Root.Poison()
		return nil, errRevokeUnconfirmed
	}
	c.accountRevoked = true
	return &RevokeResult{}, nil
}
