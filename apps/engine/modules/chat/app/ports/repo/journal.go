// Package repo declares what Chat's application asks of its own durable
// records: the lifecycle and retirement journals, the handoff chain, the
// inference ledger and the claims recovery holds on them. These are application
// values, not wire schemas.
package repo

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// JournalOpening opens one backend's lifecycle journal and keeps the writer.
// Create claims a never-used journal; Succeed replaces exactly the retirement
// the proof names with an empty journal of the next scope. Neither retries nor
// falls back to the other.
type JournalOpening interface {
	CreateJournal(context.Context) error
	SucceedJournal(context.Context, SucceedJournalParams) error
}

type SucceedJournalParams struct {
	Next   journal.Scope
	Origin CleanRetirement
}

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
	Binding           turn.TurnBinding
	Kind              journal.Kind
	Before            turn.Snapshot
	After             turn.Snapshot
	IntentDigest      string
	CallID            string
	Effect            string
	Closed            bool
	Quiescence        turn.QuiescenceEvidence
	Disposal          turn.DisposalEvidence
	ResultPublication journal.ResultPublication
}

type JournalWrite struct {
	Scope            journal.Scope
	PreviousRevision uint64
	Revision         uint64
	Entry            JournalEntry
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
// One write takes the place of another: the cancel of a turn whose pending
// prepare intent no browser was given has that intent's own revisions.
// Success means durable known publication of exactly Write; error/nil/mismatched
// receipt means uncertainty. The owner never retries, loads or compensates it.
// IO is bounded by ctx and always occurs outside Gate. A durable implementation
// must qualify atomicity/crash windows before boot uses it as admission proof.
type Journal interface {
	OpenJournal(context.Context, journal.Scope) (*JournalHead, error)
	CommitJournal(context.Context, JournalWrite) (*JournalReceipt, error)
	// RetireJournal publishes one atomic known retirement after exact clean evidence
	// validation, then closes its owned native descriptors. Failure leaves the
	// retained claim fenced. Retirement is one-shot, never a recovery API.
	RetireJournal(context.Context, journal.RetirementWrite) (*journal.RetirementReceipt, error)
}
