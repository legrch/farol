package capability

import (
	"context"
	"time"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

// The owners around the life of the connection, as the owner's commands and the
// window use them. Every one is in process.

// ConnectionAttempt names an open whose answer was lost, or said that nothing
// was published. It is never permission to open again.
type ConnectionAttempt struct {
	RequestID, OperationID string
	Unknown                bool
}

// ConnectionEvidence is the runtime a done start left ready.
type ConnectionEvidence struct {
	RuntimeGeneration  string
	ComputerGeneration uint64
	BuildID            string
}

// ConnectionAnswer is what became of one start or stop. A refused one provably
// did nothing.
type ConnectionAnswer struct {
	Status RecordStatus
	Code   string
	// RetryAt is set where a start was refused for the number made lately: when
	// one is admitted again.
	RetryAt  time.Time
	Attempt  *ConnectionAttempt
	Evidence *ConnectionEvidence
	// Gone: the client of this start is proven gone, and that is recorded.
	Gone bool
	// Begun is how many starts had been begun at this answer. ConnectionStop.Since
	// takes it.
	Begun uint64
}

// ConnectionStopped is what became of a Stop. Left says that nothing of this
// process runs, and that only the end of a client which an earlier run left is
// not confirmed.
type ConnectionStopped struct {
	ConnectionAnswer
	Left bool
}

// ConnectionState is the connector process as this process holds it.
type ConnectionState struct {
	Running, Unresolved, Starting bool
	// Recovering: what starts is the recovery of a lost connector.
	Recovering bool
	// Runtime names the running tunnel, empty where none runs.
	Runtime string
	// Session is that of the running or starting connector, or the last one of
	// this run.
	Session connector.Session
	// KeepsStopping: the lost connector is no longer started again by itself.
	KeepsStopping bool
	// Restarts are the starts of a lost connector that count against its limit.
	Restarts connector.Restarts
}

// ConnectionStop says who asks for a Stop: the owner, an installed update, or
// Quit where neither is set. Renewed is the owner's too, asked by Farol for him.
// Change is the folder flow's of the window: the session ends for a change.
// Since, where set, finishes an earlier answer: the Stop is refused while a
// start or a Stop is under way, and for good where a start begun after that
// answer sent or wrote something.
type ConnectionStop struct {
	Owner, Update, Renewed, Change bool
	Since                          *uint64
}

// ConnectionReport is the content-free account of one recovery.
type ConnectionReport struct {
	Binding                                 connector.Binding
	ComputerGeneration, ConnectorGeneration uint64
	Code, Disposition                       string
}

// ConnectionEvent is one event of the host or the owner for the supervision.
type ConnectionEvent uint8

const (
	ConnectionSuspended ConnectionEvent = iota + 1
	ConnectionResumed
	// ConnectionChanging expires what was observed: a command that may stop the
	// connector or change what it serves begins.
	ConnectionChanging
	// ConnectionStopping also never acts on the present runtime again.
	ConnectionStopping
	ConnectionClosed
	// ConnectionAbandoned: the desktop is gone. No start sends anything more,
	// and a client that is not ready is waited for no longer.
	ConnectionAbandoned
)

// ConnectionStart is one start of the connector, or its repair. Held says that the
// caller has the reservation and the slot, and Change that Farol asks it to give
// back what a change of the folders ended.
type ConnectionStart struct{ Repair, Held, Change bool }

// ConnectionStarts is the owner of the connector's starts, stops and
// supervision.
type ConnectionStarts interface {
	// State answers from memory.
	State() ConnectionState
	// Start runs one start or repair to its recorded end. Ending ctx withdraws it.
	Start(ctx context.Context, asked ConnectionStart) ConnectionAnswer
	// Stop withdraws what is under way and halts the connector. The end of ctx
	// bounds the waiting, never the halt.
	Stop(ctx context.Context, asked ConnectionStop) ConnectionStopped
	// Inherit counts the starts of a lost connector that the cores before this one
	// made, and with successor the start of this launch as one more.
	Inherit(restarts connector.Restarts, successor bool)
	// Launched ends the launch: a later start counts as a successor's no more.
	Launched()
	// Waited takes the Begun of a resume's start or a recovery that only waited
	// for an earlier client, 0 where there was none since the last call.
	Waited() uint64
	// Observe checks the transport once, with the recovery that follows.
	Observe(context.Context) []ConnectionReport
	Signal(context.Context, ConnectionEvent)
}

// LaunchWithdrawal is what became of the approved folders at a launch. Status and
// Code are the withdrawal's own.
type LaunchWithdrawal struct {
	Status RecordStatus
	Code   string
	// Settled says no vanished folder kept its evidence: a connector may start.
	Settled bool
	// Drifts are the folders that no longer compare with their saved pair, in
	// their saved order.
	Drifts []folder.Drift
	// Vanished counts the folders found gone and Withdrawn says they lost their
	// evidence.
	Vanished  int
	Withdrawn bool
}

// LaunchFolders is the owner of the approved folders as a launch asks it.
type LaunchFolders interface {
	// Withdraw withdraws the evidence of the approved folders that are gone, under
	// the reservation of the authority, which it takes and gives back itself. It
	// is asked once, and only a settled answer allows a start.
	Withdraw(context.Context) LaunchWithdrawal
}

// ConnectionLaunch is what the resume needs to know about the run that is
// starting. Settled: the host and the approved folders allow a start.
type ConnectionLaunch struct {
	Environment, BuildEnvironment string
	PreviousRunClean, Settled     bool
	// Successor: this core takes the place of one whose end the desktop saw.
	Successor bool
}

// ConnectionDrain is one update's drain as its call off needs it.
type ConnectionDrain struct {
	WasRunning      bool
	Before, Stopped *document.Object
}

// ConnectionResume is what Farol does by itself with the saved connection.
type ConnectionResume interface {
	// Launch and CalledOff answer the outcome of their run. An error is the end
	// of the waiting alone.
	Launch(context.Context, ConnectionLaunch) (string, error)
	CalledOff(context.Context, ConnectionDrain) (string, error)
	// Answered looks again after a command, and Supersede leaves the connector
	// of this launch to the owner. Started says that a start of the owner's own
	// was answered other than refused; of the Stops since, only an owner's ends its
	// context. Ended says that a stop for a change was confirmed, and whether it
	// ended a live connector; GivesBack takes that up for one start or names why
	// nothing is given back. None waits.
	Answered()
	Supersede()
	Started(context.Context)
	Ended(live bool)
	GivesBack() connector.Refusal
	// Stop takes a Stop at once and waits for the start under way; Stopped ends
	// it, also after an error.
	Stop(context.Context) error
	Stopped(StopRecord)
	Suspend()
	Wake()
	// View is what the window says about an unknown file mark, and whether Farol
	// is giving the saved connection back by itself.
	View(context.Context) (check connector.FolderCheck, restoring bool)
	Close(context.Context) error
}

// StopRecord says whether the settings took the owner's Stop. The zero value
// says that the Stop was not the owner's.
type StopRecord uint8

const (
	StopSaved StopRecord = iota + 1
	// StopUnsaved: the settings may still name a connection to give back.
	StopUnsaved
	// StopRefused: nothing was stopped or saved, but he asked.
	StopRefused
)

// KeyRecovery names a key change that can still be settled.
type KeyRecovery struct {
	Generation, Revision uint64
	TunnelID             *string
}

// KeyChange is one change of the tunnel and, with a Key, of the saved key, as
// part of saving and connecting.
type KeyChange struct {
	TunnelID string
	Key      *connector.Secret
	Recovery *KeyRecovery
}

// KeyAnswer is what became of it, with what can still be settled.
type KeyAnswer struct {
	Status   RecordStatus
	Code     string
	Recovery *KeyRecovery
}

// ConnectionKeys is the owner of the connector key.
type ConnectionKeys interface {
	// Configure makes the change of a caller that holds the reservation and the
	// slot, and runs to its end whatever becomes of ctx.
	Configure(context.Context, KeyChange) KeyAnswer
}

// TunnelAdmission is the code that refuses what was asked of the tunnel, empty
// where it is admitted.
type TunnelAdmission struct{ Refused string }

// TunnelJudgement is the code of what a sample found, empty for a healthy
// transport. Evidence says that the sample is about the runtime: a refusal
// without it says nothing.
type TunnelJudgement struct {
	Refused  string
	Evidence bool
}

// TunnelJudge is the connection's owner as the tunnel's owner asks it. It decides
// over the saved settings what the desktop may ask of the tunnel and what a
// sample says.
type TunnelJudge interface {
	// Client judges the choice of a client. Probed says that its file was asked
	// already.
	Client(ctx context.Context, probed bool) (*TunnelAdmission, error)
	// Admit judges a health check before anything is sampled.
	Admit(ctx context.Context, runtime string) (*TunnelAdmission, error)
	Judge(context.Context, connector.HealthSample) (*TunnelJudgement, error)
}
