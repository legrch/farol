package client

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// JournalEntry opens the operations log of one connection that has joined.
type JournalEntry interface {
	Open(context.Context, Member, wire.Binding) (MemberJournal, error)
}

// MemberJournal is what the calls of a connector need of the operations log
// that its process writes. Recording never waits and never fails a call.
type MemberJournal interface {
	// Begin records that a call began. The returned func records its end by the
	// answer, of which the log owner is told closed words only.
	Begin(JournalCall) (end func(answer *document.Object))
	// Label is the name the owner gives a workspace now, or the last one known;
	// empty for a workspace without one.
	Label(ctx context.Context, workspaceID string) string
	// Flush has the log owner store every record of this process, and gives the
	// writer it is kept under and its counts as JSON. It is false where that is
	// not confirmed in time: no view that misses a record may prove anything.
	Flush(ctx context.Context, within time.Duration) (writer string, diagnostics []byte, ok bool)
	// Close stores what is left, as far as its context lasts. What is recorded
	// later is lost.
	Close(context.Context)
}

// JournalCall is what the log keeps of a call that begins.
type JournalCall struct {
	Source, Kind string
	Target       JournalTarget
	// RequestID is empty for a kind that the log does not find by it.
	RequestID string
	// OperationID and SubjectID name the operations that a call about a command
	// is and is about, each empty for none.
	OperationID, SubjectID string
}

// JournalTarget is what a call is about. An empty member is left out.
type JournalTarget struct {
	WorkspaceID, RelativePath string
	// Command is the first word of a command, and nothing else of it.
	Command string
	// Unstarted says that the call is about a command that this connection did
	// not start.
	Unstarted bool
}
