// Package port defines Chat-owned lifecycle dependencies, not wire schemas.
package port

import (
	"context"

	"github.com/legrch/farol/modules/chat/domain/conversation"
	"github.com/legrch/farol/modules/chat/domain/journal"
	"github.com/legrch/farol/modules/chat/domain/selection"
	"github.com/legrch/farol/modules/chat/domain/turn"
)

type JournalHead struct {
	Root     journal.Root
	Scope    journal.Scope
	Revision uint64
}

// JournalEntry is content-free transition evidence. Before/After are projections,
// not startup admission authority. IntentDigest appears on initial admission and
// the one-shot promote-conversation transition, which enqueues that same turn;
// CallID retains resolved-call deduplication when replaying explicit transitions.
// Effect is empty or a narrow browser capability (prepare/send), never arbitrary IO.
// A pending effect remains in the journal until a second known settlement commit.
type JournalEntry struct {
	Binding                      turn.TurnBinding
	Kind                         string
	Before, After                turn.Snapshot
	IntentDigest, CallID, Effect string
	Closed                       bool
	Quiescence                   turn.QuiescenceEvidence
	Disposal                     turn.DisposalEvidence
	ResultPublication            journal.ResultPublication `json:",omitzero"`
}

type JournalWrite struct {
	Scope                      journal.Scope
	PreviousRevision, Revision uint64
	Entry                      JournalEntry
}

type JournalReceipt struct {
	Write JournalWrite
}

// Journal creates an exclusively owned EMPTY journal for a fresh incarnation.
// OpenFresh refuses existing unresolved journals, including an empty journal
// already claimed by another owner. Only an explicitly origin-qualified clean
// successor constructor may replace known retirement with an EMPTY new scope.
// It must not load a cache as fresh admission authority.
// Commit is one atomic compare-and-swap append, with exact previous/next revision.
// Success means durable known publication of exactly Write; error/nil/mismatched
// receipt means uncertainty. The owner never retries, loads or compensates it.
// IO is bounded by ctx and always occurs outside Gate. A durable implementation
// must qualify atomicity/crash windows before boot uses it as admission proof.
type Journal interface {
	OpenFresh(context.Context, journal.Scope) (*JournalHead, error)
	Commit(context.Context, JournalWrite) (*JournalReceipt, error)
}

// ResultRetention keeps transient delivery bytes outside journal/Activity.
// A successful receipt attests the exact unmodified payload, metadata and byte
// count held for delivery until the initiating client's explicit ACK. Reading/rendering is not that ACK.
// The adapter owns accepted storage/bounds; errors are never permission to retry.
type RetainRequest struct {
	Binding      turn.TurnBinding
	Result       turn.Result
	Payload      []byte
	Conversation conversation.Retained
}

type RetainReceipt struct {
	Binding      turn.TurnBinding
	Result       turn.Result
	Bytes        int
	Conversation conversation.Retained
	Publication  journal.ResultPublication
}

type ResultRetention interface {
	Retain(context.Context, RetainRequest) (*RetainReceipt, error)
}

// RetirementJournal publishes one atomic known retirement after exact clean
// evidence validation, then closes its owned native descriptors. Failure leaves
// the retained claim fenced. Retirement is one-shot, never a recovery API.
type RetirementJournal interface {
	Retire(context.Context, journal.RetirementWrite) (*journal.RetirementReceipt, error)
}

// CleanRetirement is an origin-qualified proof supplied by the actual retiring
// live owner, or trusted boot's retained known-clean receipt after that owner and
// its exact backend child terminated. It is NOT implemented by decoding disk
// history, a request DTO, retired=true, PID/time liveness or an unknown reply.
// WithRetirement makes exactly one synchronous callback with an independent
// value, under the origin's gate. No IO or owner reentry is allowed in callback;
// constructors copy it before doing physical qualification outside that gate.
// Boot owns cross-process proof retention and must preserve uncertain outcomes.
type CleanRetirement interface {
	WithRetirement(context.Context, func(*journal.RetirementReceipt) error) error
}

// ContextTurn is an original text-only admitted exchange. It is correlation
// data, not a provider request, delivery ACK or account disclosure grant.
// Source text is retained only for this live owner; no historical restoration
// or permanent transcript database is introduced.
type ContextTurn struct {
	Binding                                                     turn.TurnBinding
	Prompt, Text, ProviderUserTurnID, ProviderReplyID, ResultID string
	Complete                                                    bool
}
type ContextSnapshot struct {
	Revision  uint64
	Selection selection.Selection
	Turns     []ContextTurn
}

// ContextLease is the lifecycle owner's pin of one original source. Its single
// callback runs under the owner's gate. Present reports a typed nil lease, which
// is an absent one.
type ContextLease interface {
	Present() bool
	WithCurrent(context.Context, func(ContextSnapshot) error) error
}
