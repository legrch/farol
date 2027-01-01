package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/output"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// Commands are the attempts of the connector's commands on the root's operation
// ledger, as the connector's processes use them. Each method reads the ledger
// once, and what it answers keeps that ledger and its journal.
type Commands interface {
	// Ready reports that the root has a ledger that can be read and a journal
	// now.
	Ready() bool
	// Begin admits one attempt and claims its operation ID. A refused claim
	// finishes the attempt before the start.
	Begin(context.Context, CommandAttempt) (StartedCommand, error)
	// Find is the operation as one look at the ledger answers it to reader.
	Find(operation string, reader ProcessReader) (*FoundCommand, error)
	// Control claims the cancellation of the operation for slot, unless its
	// child already exited.
	Control(operation, handle string, slot Slot) (CommandControl, error)
	// Write claims one input of the operation's child.
	Write(CommandWrite) (CommandInput, error)
	// Jobs are the full commands of connection, in no order.
	Jobs(connection string) []process.Job
}

// CommandAttempt is what one command is admitted with.
type CommandAttempt struct {
	OperationID, Participant string
	Generation               uint64
	Full                     bool
	Owner                    Slot
	Excerpt                  output.CommandExcerpt
	Shown                    string
	// End is what a drain calls while the start prepares.
	End context.CancelFunc
}

type CommandRun struct {
	Process   Process
	Workspace client.ObservationWorkspace
	Folder    string
	KeepOpen  bool
}

// StartedCommand is the live attempt while it starts.
type StartedCommand interface {
	// Originate keeps the original scope and answers the journal's reservation
	// for it. A refusal finishes the attempt before the start.
	Originate(process.ConnectorScope) (repo.ProcessReservation, error)
	// Refuse finishes the attempt before the start.
	Refuse(error)
	// Run dispatches the child once and starts its collector. It finishes the
	// attempt itself on every path.
	Run(ctx context.Context, run CommandRun) (handle string, err error)
}

// FoundCommand is one operation as a read finds it.
type FoundCommand struct {
	Reader  FencedReader
	Journal repo.ProcessJournal
	// Process and Workspace are the live command, where it is neither missing
	// nor stored. A full command may have no Workspace.
	Process   Process
	Workspace client.ObservationWorkspace
	// Missing: this root does not own the operation; Reader is the guard over
	// no attempt.
	Missing bool
	// Stored is a command whose output is in the journal only.
	Stored *StoredCommand
}

// StoredCommand is what an attempt keeps of a published result whose output it
// no longer holds.
type StoredCommand struct {
	Facts          process.Completion
	State          process.State
	Publication    string
	Stdout, Stderr [][32]byte
}

// FencedReader is a reader that also reconciles the operation ledger inside its
// snapshots.
type FencedReader interface {
	ProcessReader
	Check(context.Context) error
}

// CommandControl is one claimed cancellation, or an exited child.
type CommandControl interface {
	Full() bool
	// Exited: nothing was claimed, and End must not be called.
	Exited() bool
	Stop(ctx context.Context, handle string) (process.CancelStatus, error)
	End(unknown bool)
}

// CommandWrite names one input of one command.
type CommandWrite struct {
	OperationID, Handle, ConnectionID string
	Sequence                          uint32
}

// CommandInput is one claimed input.
type CommandInput interface {
	Input(ctx context.Context, handle string) (client.ChildInput, error)
	End(sent, known, closed bool)
}

// OwnedCommands is the desktop owner's access to the live command ledger.
type OwnedCommands interface {
	Owned() ([]process.OwnedCommand, error)
	StopOwned(ctx context.Context, operation string) (bool, error)
}
