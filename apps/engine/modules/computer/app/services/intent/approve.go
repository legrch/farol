package intent

import (
	"context"
	"errors"
	"strconv"

	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/intent"
)

// ApproveIntentCommand approves one account for one preview.
type ApproveIntentCommand struct {
	OperationID  string
	Receipt      intent.Receipt
	Confirmation Confirmation
}

// ApproveIntentResult is the approval's receipt.
type ApproveIntentResult struct {
	Approved Approved
}

// ApproveIntent is called only for an explicit owner confirmation; observation alone
// never approves an account. The private grant belongs to the original preview,
// including its exact follow-ups.
func (s *Service) ApproveIntent(ctx context.Context, cmd ApproveIntentCommand) (*ApproveIntentResult, error) {
	s.deps.Effects.Lock()
	defer s.deps.Effects.Unlock()
	in := cmd.Confirmation
	if ctx == nil || ctx.Err() != nil || in.ConfirmedPrincipalKey != in.PrincipalKey {
		return nil, domain.IntentRefusal("read_intent_account_invalid")
	}
	c, err := s.lookup(cmd.Receipt)
	if err != nil {
		return nil, err
	}
	if c.withdrawn {
		return nil, domain.IntentRefusal("read_intent_account_retired")
	}
	if c.accountReceipt != nil {
		if c.accountInput == nil || *c.accountInput != in {
			return nil, domain.IntentRefusal("read_intent_account_conflict")
		}
		return &ApproveIntentResult{Approved: *c.accountReceipt}, nil
	}
	if c.promoted != nil || c.account != nil {
		return nil, domain.IntentRefusal("read_intent_account_already_selected")
	}
	if !s.deps.Root.Active(c.fence) {
		return nil, domain.IntentRefusal("read_intent_authority_withdrawn")
	}
	account, err := c.owner.Account(s.deps.Approvals.IntentClock())
	if err != nil {
		return nil, err
	}
	id, err := s.deps.IDs.NewID()
	if err != nil {
		return nil, err
	}
	if err = s.deps.Claim.Consume(cmd.OperationID); err != nil {
		return nil, err
	}
	observed, _ := strconv.ParseUint(in.ObservedAtMillis, 10, 64)
	expires, _ := strconv.ParseUint(in.ExpiresAtMillis, 10, 64)
	// A known policy refusal precedes grant creation. The claim stays consumed:
	// it does not authorize automatic retry.
	if err = account.Approve(ctx, peerport.ApproveParams{
		ApprovalID: id,
		Revision:   0,
		Seen: peerport.IntentObservation{
			State:            in.State,
			Source:           in.Source,
			PrincipalKey:     in.PrincipalKey,
			ObservedAtMillis: observed,
			ExpiresAtMillis:  expires,
		},
	}); err != nil {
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
	approved := Approved{
		ApprovalID:   id,
		PrincipalKey: in.ConfirmedPrincipalKey,
	}
	retained := approved
	c.accountInput, c.accountReceipt = &in, &retained
	return &ApproveIntentResult{Approved: approved}, nil
}

var errAccountUnconfirmed = errors.New("read_intent_account_unconfirmed")

// Confirmation is the owner's explicit word on one retained account
// observation, kept exactly as it was sent so that a replay compares exactly.
type Confirmation struct {
	ConfirmedPrincipalKey string
	State                 string
	Source                string
	PrincipalKey          string
	ObservedAtMillis      string
	ExpiresAtMillis       string
}

// Approved is the receipt of an approval. Copying it selects no grant.
type Approved struct {
	ApprovalID   string
	PrincipalKey string
}
