package intent

import (
	"context"
	"errors"

	"github.com/legrch/farol/modules/chat/contracts/conversation"
	"github.com/legrch/farol/modules/computer/app/ports/peer"
	intentdomain "github.com/legrch/farol/modules/computer/domain/intent"
)

var errAccountUnavailable = errors.New("chat_account_unavailable")

// account keeps the private grant of one explicit approval. A legacy
// unqualified route does not acquire account authority by omission.
type account struct {
	scope      conversation.AccountScope
	owner      *conversation.Account
	grant      *conversation.AccountGrant
	approvalID string
}

// Approve grants the observed principal; a policy refusal stays known.
func (a *account) Approve(ctx context.Context, approvalID string, revision uint64, seen peer.IntentObservation) error {
	grant, err := a.owner.Approve(ctx, approvalID, revision, conversation.AccountSnapshot{State: seen.State, Source: seen.Source, PrincipalKey: seen.PrincipalKey, ObservedAtMillis: seen.ObservedAtMillis, ExpiresAtMillis: seen.ExpiresAtMillis})
	if err != nil {
		var refusal *conversation.AccountRefusal
		if errors.As(err, &refusal) {
			return intentdomain.Refusal(refusal.Code)
		}
		return err
	}
	a.grant, a.approvalID = grant, approvalID
	return nil
}

// Revoke withdraws the grant.
func (a *account) Revoke(ctx context.Context, revision uint64) (uint64, error) {
	return a.owner.Revoke(ctx, revision)
}

// Guard takes an immutable fact copy before the outer guards. That read cannot
// authorize a Send: the later Chat guard independently checks the same entire
// verification.
func (a *account) Guard(ctx context.Context, current peer.IntentSend) (peer.CurrentTaskAdmission, error) {
	if a == nil || a.grant == nil || current == nil {
		return nil, unavailable()
	}
	seen, err := current.AccountSnapshot(ctx)
	if err != nil || seen == nil {
		return nil, unavailable()
	}
	return &guarded{grant: a.grant, scope: a.scope, approvalID: a.approvalID, current: current,
		seen: conversation.AccountSnapshot{State: seen.State, Source: seen.Source, PrincipalKey: seen.PrincipalKey, ObservedAtMillis: seen.ObservedAtMillis, ExpiresAtMillis: seen.ExpiresAtMillis}}, nil
}

func unavailable() error { return errAccountUnavailable }

func accountScope(b conversation.Binding) conversation.AccountScope {
	return conversation.AccountScope{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration, OwnerID: b.OwnerID, SessionID: b.SessionID}
}

// guarded is one Send's admission under the account grant.
type guarded struct {
	grant      *conversation.AccountGrant
	scope      conversation.AccountScope
	approvalID string
	seen       conversation.AccountSnapshot
	current    peer.CurrentTaskAdmission
}

// WithCurrent holds the grant around the exact Send. Computer and activation
// guards are held by the caller. No browser or network IO and no owner mutation
// runs under account then exact Chat dispatch guards.
func (g *guarded) WithCurrent(ctx context.Context, inspect func(*peer.TaskBinding) error) error {
	if g == nil || g.current == nil || inspect == nil {
		return unavailable()
	}
	return g.grant.WithCurrent(ctx, g.scope, g.approvalID, g.seen, func() error {
		return g.current.WithCurrent(ctx, inspect)
	})
}
