package conversation

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	approvalcap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/approval"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/account"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
)

// AccountScope names the one conversation an account approval belongs to.
type AccountScope struct {
	ProfileID         string
	BackendGeneration string
	OwnerID           string
	SessionID         string
}

// AccountGate serializes one approval owner. Composition supplies it.
type AccountGate interface {
	Lock()
	Unlock()
}

// AccountClock reads wall-clock milliseconds.
type AccountClock interface {
	NowMillis() uint64
}

// AccountRefusal is a known policy refusal of an approval: no grant exists.
type AccountRefusal string

func (r AccountRefusal) Error() string {
	return string(r)
}

// approvals is what Account asks of the approval owner it opened.
type approvals interface {
	capabilityport.AccountOwner
	Revoke(context.Context, uint64) (uint64, error)
}

// Account is one private, in-memory explicit account approval owner. Trusted
// composition opens it only for an explicit owner confirmation.
type Account struct {
	owner approvals
}

// service is the owner, or the nil one that refuses a zero Account.
func (a *Account) service() approvals {
	if a.owner == nil {
		return (*approvalcap.Capability)(nil)
	}
	return a.owner
}

// NewAccount opens an owner without a grant.
func NewAccount(scope AccountScope, gate AccountGate, clock AccountClock) (*Account, error) {
	owner, err := approvalcap.New(toScope(scope), gate, clock)
	if err != nil {
		return nil, err
	}
	return &Account{owner: owner}, nil
}

// AccountGrant is one approval's private live grant. It has no fields a
// consumer can read and cannot be rebuilt from identifiers.
type AccountGrant struct {
	grant capabilityport.AccountGrant
}

// Approve grants the observed principal at the expected revision.
func (a *Account) Approve(ctx context.Context, approvalID string, expectedRevision uint64, observation AccountSnapshot) (*AccountGrant, error) {
	if a == nil {
		return nil, domain.ErrApprovalInvalid
	}
	approved, err := a.service().Approve(ctx, capabilityport.ApproveParams{
		ApprovalID:       approvalID,
		ExpectedRevision: expectedRevision,
		Observation:      toObservation(observation),
	})
	if err != nil {
		var code domain.ApprovalCode
		if errors.As(err, &code) {
			return nil, AccountRefusal(code)
		}
		return nil, err
	}
	return &AccountGrant{grant: approved}, nil
}

// Revoke withdraws the current grant and returns the new revision. The product
// asks no revocation of one read-only approval; its tests withdraw grants here.
func (a *Account) Revoke(ctx context.Context, expectedRevision uint64) (uint64, error) {
	if a == nil {
		return 0, domain.ErrApprovalInvalid
	}
	return a.service().Revoke(ctx, expectedRevision)
}

// WithCurrent runs inspect while this exact grant is current for the scope, the
// selected approval and the fresh observation. inspect performs no IO and does
// not reenter the owner.
func (g *AccountGrant) WithCurrent(ctx context.Context, scope AccountScope, approvalID string, observation AccountSnapshot, inspect func() error) error {
	if g == nil || g.grant == nil || inspect == nil {
		return domain.ErrApprovalInvalid
	}
	return g.grant.WithCurrent(ctx, capabilityport.WithCurrentParams{
		Scope:       toScope(scope),
		ApprovalID:  approvalID,
		Observation: toObservation(observation),
	}, func(account.Approval) error { return inspect() })
}

func toScope(s AccountScope) account.Scope {
	return account.Scope{
		ProfileID:         s.ProfileID,
		BackendGeneration: s.BackendGeneration,
		OwnerID:           s.OwnerID,
		SessionID:         s.SessionID,
	}
}

func toObservation(o AccountSnapshot) approval.AccountObservation {
	return approval.AccountObservation{
		State:            o.State,
		Source:           o.Source,
		PrincipalKey:     o.PrincipalKey,
		ObservedAtMillis: o.ObservedAtMillis,
		ExpiresAtMillis:  o.ExpiresAtMillis,
	}
}
