package port

import (
	"context"

	"github.com/legrch/farol/modules/chat/domain/approval"
	"github.com/legrch/farol/modules/chat/domain/selection"
)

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

// ModelResolver maps the configured policy and one request to a detached
// capture for the confirmed account.
type ModelResolver interface {
	Resolve(policy ModelPolicy, requested ModelRequest, profiles []BrowserModelProfile, accountID string) (*ModelSelectionCapture, error)
}

// BrowserModel is one account-scoped model mapping retained from a capture.
// Recheck judges the same capture and source at a later instant.
type BrowserModel interface {
	Resolved() selection.Resolved
	Recheck(nowMillis uint64) error
}

// BrowserModels maps a capture to the account-scoped model policy.
type BrowserModels interface {
	Correlate(capture ModelSelectionCapture, approval AccountApproval, observation approval.AccountObservation, nowMillis uint64) (BrowserModel, error)
}
