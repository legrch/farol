package capability

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/account"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
)

// AccountGrant is one explicit account approval as its owner retains it. The
// inspection runs under that owner's gate against a fresh observation; a value
// copy of the approval is not this grant.
type AccountGrant interface {
	WithCurrent(context.Context, WithCurrentParams, func(account.Approval) error) error
}

type WithCurrentParams struct {
	Scope       account.Scope
	ApprovalID  string
	Observation approval.AccountObservation
}

// ApprovedAccount pairs a retained grant with the approval ID it was minted
// for.
type ApprovedAccount struct {
	Grant      AccountGrant
	ApprovalID string
}

// AccountOwner grants the approval that every turn of one conversation shares.
type AccountOwner interface {
	Approve(context.Context, ApproveParams) (AccountGrant, error)
}

type ApproveParams struct {
	ApprovalID       string
	ExpectedRevision uint64
	Observation      approval.AccountObservation
}

// AccountOwners opens the approval owner of a new conversation.
type AccountOwners interface {
	Open(OpenParams) (AccountOwner, error)
}

type OpenParams struct {
	Scope account.Scope
	Clock clientport.AccountClock
}
