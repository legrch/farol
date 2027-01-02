package client

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

type LogOpenParams struct {
	Member  Member
	Binding identity.Binding
}

// LogEntry opens the operations log of one connection that has joined.
type LogEntry interface {
	Open(context.Context, LogOpenParams) (MemberLog, error)
}

type FlushResult struct {
	Writer      string
	Diagnostics []byte
	OK          bool
}

// MemberLog is what the calls of a connector need of the operations log
// that its process writes. Recording never waits and never fails a call.
type MemberLog interface {
	// Begin records that a call began. The returned func records its end by the
	// answer, of which the log owner is told closed words only.
	Begin(LogCall) (end func(answer *document.Object))
	// Label is the name the owner gives a workspace now, or the last one known;
	// empty for a workspace without one.
	Label(ctx context.Context, workspaceID string) string
	// Flush has the log owner store every record of this process, and gives the
	// writer it is kept under and its counts as JSON. OK is false where that is
	// not confirmed in time: no view that misses a record may prove anything.
	Flush(ctx context.Context, within time.Duration) *FlushResult
	// Close stores what is left, as far as its context lasts. What is recorded
	// later is lost.
	Close(context.Context)
}

// LogCall is what the log keeps of a call that begins.
type LogCall struct {
	Source string
	Kind   string
	Target JournalTarget
	// RequestID is empty for a kind that the log does not find by it.
	RequestID string
	// OperationID and SubjectID name the operations that a call about a command
	// is and is about, each empty for none.
	OperationID string
	SubjectID   string
}

// JournalTarget is what a call is about. An empty member is left out.
type JournalTarget struct {
	WorkspaceID  string
	RelativePath string
	// Command is the first word of a command, and nothing else of it.
	Command string
	// Unstarted says that the call is about a command that this connection did
	// not start.
	Unstarted bool
}
