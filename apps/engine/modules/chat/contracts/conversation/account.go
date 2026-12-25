package conversation

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/approval"
	domainapproval "github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
)

// AccountScope names the one conversation an account approval belongs to.
type AccountScope struct{ ProfileID, BackendGeneration, OwnerID, SessionID string }

// AccountGate serializes one approval owner. Composition supplies it.
type AccountGate interface {
	Lock()
	Unlock()
}

// AccountClock reads wall-clock milliseconds.
type AccountClock interface{ NowMillis() uint64 }

// AccountRefusal is a known policy refusal of an approval: no grant exists.
type AccountRefusal struct{ Code string }

func (r *AccountRefusal) Error() string { return r.Code }

// approvals is what Account asks of the approval owner it opened.
type approvals interface {
	Approve(context.Context, approval.ApproveCommand) (*approval.ApproveResult, error)
	Revoke(context.Context, approval.RevokeCommand) (*approval.RevokeResult, error)
}

// Account is one private, in-memory explicit account approval owner. Trusted
// composition opens it only for an explicit owner confirmation.
type Account struct{ owner approvals }

// service is the owner, or the nil one that refuses a zero Account.
func (a *Account) service() approvals {
	if a.owner == nil {
		return (*approval.Service)(nil)
	}
	return a.owner
}

// NewAccount opens an owner without a grant.
func NewAccount(scope AccountScope, gate AccountGate, clock AccountClock) (*Account, error) {
	owner, err := approval.New(toScope(scope), gate, clock)
	if err != nil {
		return nil, err
	}
	return &Account{owner: owner}, nil
}

// AccountGrant is one approval's private live grant. It has no fields a
// consumer can read and cannot be rebuilt from identifiers.
type AccountGrant struct{ grant *approval.Grant }

// Approve grants the observed principal at the expected revision.
func (a *Account) Approve(ctx context.Context, approvalID string, expectedRevision uint64, observation AccountSnapshot) (*AccountGrant, error) {
	if a == nil {
		return nil, domainapproval.Invalid
	}
	approved, err := a.service().Approve(ctx, approval.ApproveCommand{ApprovalID: approvalID, ExpectedRevision: expectedRevision, Observation: toObservation(observation)})
	if err != nil {
		var code domainapproval.Code
		if errors.As(err, &code) {
			return nil, &AccountRefusal{Code: string(code)}
		}
		return nil, err
	}
	return &AccountGrant{grant: approved.Grant}, nil
}

// Revoke withdraws the current grant and returns the new revision. The product
// asks no revocation of one read-only approval; its tests withdraw grants here.
func (a *Account) Revoke(ctx context.Context, expectedRevision uint64) (uint64, error) {
	if a == nil {
		return 0, domainapproval.Invalid
	}
	revoked, err := a.service().Revoke(ctx, approval.RevokeCommand{ExpectedRevision: expectedRevision})
	if err != nil {
		return 0, err
	}
	return revoked.Revision, nil
}

// WithCurrent runs inspect while this exact grant is current for the scope, the
// selected approval and the fresh observation. inspect performs no IO and does
// not reenter the owner.
func (g *AccountGrant) WithCurrent(ctx context.Context, scope AccountScope, approvalID string, observation AccountSnapshot, inspect func() error) error {
	if g == nil || inspect == nil {
		return domainapproval.Invalid
	}
	return g.grant.WithCurrent(ctx, toScope(scope), approvalID, toObservation(observation), func(client.AccountApproval) error { return inspect() })
}

func toScope(s AccountScope) client.AccountScope {
	return client.AccountScope{ProfileID: s.ProfileID, BackendGeneration: s.BackendGeneration, OwnerID: s.OwnerID, SessionID: s.SessionID}
}

func toObservation(o AccountSnapshot) domainapproval.AccountObservation {
	return domainapproval.AccountObservation{State: o.State, Source: o.Source, PrincipalKey: o.PrincipalKey, ObservedAtMillis: o.ObservedAtMillis, ExpiresAtMillis: o.ExpiresAtMillis}
}
