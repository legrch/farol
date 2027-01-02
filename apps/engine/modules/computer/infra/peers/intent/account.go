package intent

import (
	"context"
	"errors"

	conversationpeer "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

var errAccountUnavailable = errors.New("chat_account_unavailable")

// account keeps the private grant of one explicit approval. A legacy
// unqualified route does not acquire account authority by omission.
type account struct {
	scope      conversationpeer.AccountScope
	owner      *conversationpeer.Account
	grant      *conversationpeer.AccountGrant
	approvalID string
}

// Approve grants the observed principal; a policy refusal stays known.
func (a *account) Approve(ctx context.Context, params peerport.ApproveParams) error {
	approvalID := params.ApprovalID
	revision := params.Revision
	seen := params.Seen

	grant, err := a.owner.Approve(ctx, approvalID, revision, conversationpeer.AccountSnapshot{
		State:            seen.State,
		Source:           seen.Source,
		PrincipalKey:     seen.PrincipalKey,
		ObservedAtMillis: seen.ObservedAtMillis,
		ExpiresAtMillis:  seen.ExpiresAtMillis,
	})
	if err != nil {
		var refusal conversationpeer.AccountRefusal
		if errors.As(err, &refusal) {
			return domain.IntentRefusal(refusal)
		}
		return err
	}
	a.grant, a.approvalID = grant, approvalID
	return nil
}

// Guard takes an immutable fact copy before the outer guards. That read cannot
// authorize a Send: the later Chat guard independently checks the same entire
// verification.
func (a *account) Guard(ctx context.Context, current peerport.IntentSend) (peerport.CurrentTaskAdmission, error) {
	if a == nil || a.grant == nil || current == nil {
		return nil, unavailable()
	}
	seen, err := current.AccountSnapshot(ctx)
	if err != nil || seen == nil {
		return nil, unavailable()
	}
	return &guarded{
		grant:      a.grant,
		scope:      a.scope,
		approvalID: a.approvalID,
		current:    current,
		seen: conversationpeer.AccountSnapshot{
			State:            seen.State,
			Source:           seen.Source,
			PrincipalKey:     seen.PrincipalKey,
			ObservedAtMillis: seen.ObservedAtMillis,
			ExpiresAtMillis:  seen.ExpiresAtMillis,
		},
	}, nil
}

func unavailable() error { return errAccountUnavailable }

func accountScope(b conversationpeer.Binding) conversationpeer.AccountScope {
	return conversationpeer.AccountScope{
		ProfileID:         b.ProfileID,
		BackendGeneration: b.BackendGeneration,
		OwnerID:           b.OwnerID,
		SessionID:         b.SessionID,
	}
}

// guarded is one Send's admission under the account grant.
type guarded struct {
	grant      *conversationpeer.AccountGrant
	scope      conversationpeer.AccountScope
	approvalID string
	seen       conversationpeer.AccountSnapshot
	current    peerport.CurrentTaskAdmission
}

// WithCurrent holds the grant around the exact Send. Computer and activation
// guards are held by the caller. No browser or network IO and no owner mutation
// runs under account then exact Chat dispatch guards.
func (g *guarded) WithCurrent(ctx context.Context, inspect func(*authority.Binding) error) error {
	if g == nil || g.current == nil || inspect == nil {
		return unavailable()
	}
	return g.grant.WithCurrent(ctx, g.scope, g.approvalID, g.seen, func() error {
		return g.current.WithCurrent(ctx, inspect)
	})
}
