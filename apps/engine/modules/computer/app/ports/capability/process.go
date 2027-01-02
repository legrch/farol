package capability

import (
	"context"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

type ProcessRetainedParams struct {
	Result    process.Completion
	State     process.State
	Reader    ProcessReader
	Workspace clientport.ObservationWorkspace
}

type AuthorizeParams struct {
	Reader  ProcessReader
	Inspect func() error
}

// ProcessEngine is the engine of one command, as the connector's processes ask
// it.
type ProcessEngine interface {
	// Open is the live command of one selected operation. It neither reserves
	// nor spawns anything.
	Open(ProcessStart) (Process, error)
	// Retained reads a result the caller has proven, with or without its
	// output, under the current READ authority.
	Retained(ProcessRetainedParams) (RetainedProcess, error)
	// Authorize runs Inspect once under the current authority to control a full
	// command.
	Authorize(context.Context, AuthorizeParams) error
}

// ProcessStart is what one command is started with.
type ProcessStart struct {
	OperationID string
	// Scope is the original provenance, the same the reservation was given.
	Scope process.ConnectorScope
	// Lease is the admitted execution. Background is what the handed-off child
	// runs under, nil for a command without full access.
	Lease        Execution
	Background   Execution
	Prepared     clientport.Prepared
	Reservations repoport.ProcessReservation
}

// ProcessReader is a later current READ lifetime with its read scope.
// WithSnapshot must serialize current Computer, admission and connector owners
// (including withdrawal), call inspect exactly once with independent values,
// refuse any change to the selected full binding, and perform no native IO under
// inspect. Binding, Deadline and ConnectorScope are immutable values. This port
// grants no Spawn, renewal or retry, and it never replaces the process's
// original execution lease.
type ProcessReader interface {
	repoport.AccessRepository
	Binding() authority.Binding
	Deadline() time.Time
	ConnectorScope() process.ReadScope
}

type ProcessReadParams struct {
	Reader    ProcessReader
	Workspace clientport.ObservationWorkspace
	Handle    string
	Window    process.Window
}

// Process is the live object of one command.
type Process interface {
	// Dispatch reserves and spawns the child and answers its handle. It never
	// spawns twice.
	Dispatch(context.Context) (handle string, err error)
	// Read reads one window of the child's output under the reader.
	Read(context.Context, ProcessReadParams) (*process.Reading, error)
	// Stop asks the child to end, once.
	Stop(ctx context.Context, handle string) (process.CancelStatus, error)
	// Input is the child's input, under the original execution.
	Input(ctx context.Context, handle string) (clientport.ChildInput, error)
	// Wait waits once for the child's completion notification.
	Wait(context.Context) error
	// Capture collects the complete result of the completed child.
	Capture(context.Context) (*process.Completion, error)
	// Handle is empty until the child started. Recorded reports that the journal
	// held the operation before this command.
	Handle() string
	Started() bool
	Recorded() bool
}

type RetainedProcessReadParams struct {
	Handle string
	Window process.Window
}

type SelectParams struct {
	Handle string
	Window process.Window
}

type AnswerParams struct {
	Window process.Window
	Stdout []byte
	Stderr []byte
}

// RetainedProcess reads one retained result.
type RetainedProcess interface {
	// Read reads one window of a result held whole.
	Read(context.Context, RetainedProcessReadParams) (*process.Reading, error)
	// Select answers the window in the positions of the result's bytes, and
	// refuses one that names no part of it. Answer discloses the bytes of that
	// window of a result whose output lies in the journal.
	Select(SelectParams) (process.Window, error)
	Answer(context.Context, AnswerParams) (*process.Reading, error)
}
