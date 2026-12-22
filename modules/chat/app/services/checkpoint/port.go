// Package checkpoint composes bounded selection with original Chat source
// observations. It does not own a database, grant, dispatcher or compaction RPC.
package checkpoint

import (
	"context"
	"github.com/legrch/farol/modules/chat/domain/budget"
)

type Source interface {
	// Read must return original immutable events under current disclosure authority.
	// Completed-only/text-only catalogues cannot satisfy this complete-source port.
	Read(context.Context, budget.Binding) (budget.Source, error)
	// Check pins the SAME activation, account, model and exact source head. It
	// never re-admits an old lease or derives authority from a SourceRef.
	Check(context.Context, budget.SourceRef) error
}
type Digester interface{ Digest([]byte) (string, error) }

// Intent is the one publication as the store admits it and later observes it.
type Intent struct {
	Checkpoint budget.Checkpoint
	Expected   budget.SourceRef
	SHA256     string
}
type Publication struct {
	CheckpointID, OperationID, SHA256 string
	Source                            budget.SourceRef
}

// CheckpointStore is a requested narrow extension of the existing checkpoint
// owner, not a new store implementation. Publish must atomically check the exact
// source head/current lease and record the operation once. Observe never writes,
// acknowledges delivery or turns an uncertain publication into retry permission.
// PublishRefused with a nil receipt is permitted only with proof of no write;
// every other external error is conservatively publication UNKNOWN.
// Observe nil,nil means proven absence of an operation, including admission or
// UNKNOWN intent. Uncertain/missing bookkeeping must return error, never absence.
type CheckpointStore interface {
	Publish(context.Context, Intent) (*Publication, error)
	Observe(context.Context, string, string) (*Intent, error)
}

// SummaryInput is the detached original selection one summary may read.
type SummaryInput struct {
	CheckpointID, OperationID string
	Source                    budget.SourceRef
	PromptVersion             string
	Events                    []budget.Event
}

// Optional summaries are untrusted data. A network implementation must provide
// its own accepted durable one-shot admission and observation semantics and
// separately approved provider usage. None is composed by this package.
type Summarizer interface {
	Summarize(context.Context, SummaryInput) (*budget.Summary, error)
}
