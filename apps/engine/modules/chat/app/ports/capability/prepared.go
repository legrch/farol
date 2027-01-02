package capability

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
)

// Prepared is the one prepared task. A failure of kind failure.Refused wrote and
// sent nothing; one of kind failure.Unknown may have written the intent.
type Prepared interface {
	// Recover removes, at the start of the app, the copies that an earlier run
	// did not.
	Recover(ctx context.Context) error
	// Current writes nothing. refusal is empty when a preview may be made;
	// verdict is that of the preview named by id.
	Current(context.Context, CurrentParams) (*CurrentResult, error)
	// Prepare holds one task beside the preview shown and names when it is over,
	// with the private copies of an attachment one.
	Prepare(context.Context, PrepareTaskParams) (*PrepareResult, error)
	// Submit asks for the one Send of the held attachment task.
	Submit(context.Context, SubmitParams) (*PreparedSubmission, error)
	// Finish keeps what the granted Send leaves, once.
	Finish(ctx context.Context, ended PreparedEnd) (*PreparedFinish, error)
	// Cancel gives a task up. keepRecord leaves the ledger's record to the next
	// start.
	Cancel(context.Context, CancelParams) (*PreparedCancellation, error)
}

type CurrentParams struct {
	Kind      operation.Kind
	Workspace string
	ID        string
	Shown     string
	Facts     task.Facts
}

type CurrentResult struct {
	Refusal string
	Verdict task.Verdict
}

type PrepareTaskParams struct {
	ID        string
	Shown     string
	Kind      operation.Kind
	Workspace string
	Facts     task.Facts
	Paths     []string
}

type PrepareResult struct {
	Until time.Time
	Files []task.File
}

type SubmitParams struct {
	ID    string
	Facts task.Facts
	Saved bool
}

type CancelParams struct {
	ID         string
	KeepRecord bool
}

// PreparedSubmission permits the Send only where Granted, of the Message with the
// Files; otherwise Verdict says why not and no intent was written. Dropped is
// what became of a preview whose verdict gives it up.
type PreparedSubmission struct {
	Granted bool
	Message string
	Files   []task.File
	Verdict task.Verdict
	Dropped *PreparedCancellation
}

// PreparedCancellation says whether the private copies are gone, or will be as
// soon as their copy ends. Discard is why the record was not discarded.
type PreparedCancellation struct {
	Removed bool
	Discard error
}

// PreparedEnd says how the page of the granted Send ended. Page is nil where the
// saved conversation may not be changed any more.
type PreparedEnd struct {
	ID         string
	State      operation.State
	Code       string
	Deltas     int64
	Characters int64
	Page       *conversation.Shown
}

// PreparedFinish has what became of the copies, the saved conversation and the
// ledger's result. An error says by its kind whether it may have been written.
type PreparedFinish struct {
	Removed   bool
	Saved     *conversation.Known
	SavedErr  error
	Record    operation.Record
	RecordErr error
}
