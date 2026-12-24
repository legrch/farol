package client

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
)

// AccountScope is independently pinned by trusted composition, including the
// backend incarnation. It is not inferred from a request or a provider snapshot.
type AccountScope struct {
	ProfileID, BackendGeneration, OwnerID, SessionID string
}

// AccountClock is injected and sampled under the owner's Gate. Implementations
// must perform no IO and must not reenter the owner.
type AccountClock interface {
	NowMillis() uint64
}

// AccountApproval is an independent immutable value projection, not a capability.
// Copying or decoding it cannot mint a private current Grant.
type AccountApproval struct {
	Scope        AccountScope
	ApprovalID   string
	Revision     uint64
	PrincipalKey string
}

// AccountGrant is one explicit account approval as its owner retains it. The
// inspection runs under that owner's gate against a fresh observation; a value
// copy of the approval is not this grant.
type AccountGrant interface {
	WithCurrent(context.Context, AccountScope, string, approval.AccountObservation, func(AccountApproval) error) error
}

// ConsentGrant is a retained grant whose holder can tell a typed nil, which is
// an absent one.
type ConsentGrant interface {
	AccountGrant
	Present() bool
}

// ApprovedAccount pairs a retained grant with the approval ID it was minted
// for.
type ApprovedAccount struct {
	Grant      AccountGrant
	ApprovalID string
}

// AccountOwner is the approval owner that every turn of one conversation
// shares. Implementations are comparable, so a registry can key on them.
type AccountOwner interface {
	Approve(ctx context.Context, approvalID string, expectedRevision uint64, observation approval.AccountObservation) (AccountGrant, error)
	Revision(context.Context) (uint64, error)
	Revoke(ctx context.Context, expectedRevision uint64) (uint64, error)
}

// AccountOwners opens the approval owner of a new conversation.
type AccountOwners interface {
	Open(AccountScope, AccountClock) (AccountOwner, error)
}
