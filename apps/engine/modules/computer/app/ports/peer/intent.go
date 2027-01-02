package peer

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/intent"
)

// A read intent is one admitted preview of the Chat owner: it may read through
// Computer before anything is sent. These are the ports of its owner and the
// account facts they read; the values are those of domain/intent.

// IntentObservation is a detached account fact, never a grant or an approval.
type IntentObservation struct {
	State            string
	Source           string
	PrincipalKey     string
	ObservedAtMillis uint64
	ExpiresAtMillis  uint64
}

// IntentClock reads wall-clock milliseconds for account approvals.
type IntentClock interface {
	NowMillis() uint64
}

type ResolveParams struct {
	Request intent.Request
	Account string
}

// IntentCatalogue resolves one trusted host's configured models.
type IntentCatalogue interface {
	Resolve(ResolveParams) (*intent.Capture, error)
}

type AdmitParams struct {
	Binding intent.Binding
	Digest  string
}

// IntentChat admits previews in the Chat owner.
type IntentChat interface {
	// Admit returns no owner with an error.
	Admit(context.Context, AdmitParams) (IntentOwner, error)
}

type PromoteParams struct {
	Promotion intent.Promotion
	Authorize func(context.Context, IntentSend) error
}

// IntentOwner is the one Chat owner of an admitted preview.
type IntentOwner interface {
	// Current is the owner's admission guard.
	Current() (CurrentTaskAdmission, error)
	// Account opens a private one-shot approval owner for the preview.
	Account(IntentClock) (IntentAccount, error)
	// Promote turns the preview into a staged turn whose every Send is
	// authorized by the callback. It returns no turn with an error, and an
	// intent.Refusal when Chat stayed busy, so that nothing was captured.
	Promote(context.Context, PromoteParams) (IntentTurn, error)
	Withdraw(context.Context) error
}

type ApproveParams struct {
	ApprovalID string
	Revision   uint64
	Seen       IntentObservation
}

// IntentAccount is one private account approval owner. Its grant never leaves
// it and cannot be rebuilt from identifiers.
type IntentAccount interface {
	Approve(context.Context, ApproveParams) error
	// Guard reads the Send's account facts now and returns the admission that
	// checks the grant and then the exact Send.
	Guard(context.Context, IntentSend) (CurrentTaskAdmission, error)
}

// IntentSend is the live dispatch capability of one Send.
type IntentSend interface {
	CurrentTaskAdmission
	AccountSnapshot(context.Context) (*IntentObservation, error)
}

type RetainParams struct {
	ID         string
	BeforeSend func(context.Context) error
}

// IntentTurn is a promoted turn. It is staged: Chat does not queue it, and it
// cannot Send, before Confirm.
type IntentTurn interface {
	// Retain registers the turn under ID with a check ahead of every Send.
	Retain(context.Context, RetainParams) (intent.Handle, error)
	// Confirm queues the staged turn and holds Chat's writer until live answers:
	// true publishes the turn, false cancels it before any preparation could
	// reserve it. live must not call into Chat. The context bounds only the wait
	// for the writer. An error leaves the outcome unknown.
	Confirm(ctx context.Context, live func() bool) error
}

type Approvals interface {
	IntentClock() IntentClock
}
