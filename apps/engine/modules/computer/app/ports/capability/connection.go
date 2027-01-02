package capability

import (
	"context"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/host"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

type InheritParams struct {
	Restarts  connector.Restarts
	Successor bool
}

// The owners around the life of the connection, as the owner's commands and the
// window use them. Every one is in process.

// ConnectionAnswer is what became of one start or stop. A refused one provably
// did nothing.
type ConnectionAnswer struct {
	Status connector.RecordStatus
	Code   string
	// RetryAt is set where a start was refused for the number made lately: when
	// one is admitted again.
	RetryAt  time.Time
	Attempt  *connection.Attempt
	Evidence *connection.Evidence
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

// ConnectionStop says who asks for a Stop: the owner or
// Quit where neither is set. Renewed is the owner's too, asked by Farol for him.
// Change is the folder flow's of the window: the session ends for a change.
// Since, where set, finishes an earlier answer: the Stop is refused while a
// start or a Stop is under way, and for good where a start begun after that
// answer sent or wrote something.
type ConnectionStop struct {
	Owner   bool
	Renewed bool
	Change  bool
	Since   *uint64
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
// back what a change of the folders ended. Resume says that the start or the
// repair is that of the launch, which restores the saved runtime.
type ConnectionStart struct {
	Repair bool
	Held   bool
	Change bool
	Resume bool
}

// ConnectionStarts is the owner of the connector's starts, stops and
// supervision.
type ConnectionStarts interface {
	// State answers from memory.
	State() connector.Process
	// Start runs one start or repair to its recorded end. Ending ctx withdraws it.
	Start(ctx context.Context, asked ConnectionStart) ConnectionAnswer
	// Stop withdraws what is under way and halts the connector. The end of ctx
	// bounds the waiting, never the halt.
	Stop(ctx context.Context, asked ConnectionStop) ConnectionStopped
	// Inherit counts the starts of a lost connector that the cores before this one
	// made, and with successor the start of this launch as one more.
	Inherit(InheritParams)
	// Launched ends the launch: a later start counts as a successor's no more.
	Launched()
	// Waited takes the Begun of a resume's start or a recovery that only waited
	// for an earlier client, 0 where there was none since the last call.
	Waited() uint64
	// Observe checks the transport once, with the recovery that follows.
	Observe(context.Context) []connection.Report
	Signal(context.Context, ConnectionEvent)
}

// LaunchFolders is the owner of the approved folders as a launch asks it.
type LaunchFolders interface {
	// Withdraw withdraws the evidence of the approved folders that are gone, under
	// the reservation of the authority, which it takes and gives back itself. It
	// is asked once, and only a settled answer allows a start.
	Withdraw(context.Context) connector.LaunchWithdrawal
}

// ConnectionLaunch is what the resume needs to know about the run that is
// starting. Settled: the host and the approved folders allow a start.
type ConnectionLaunch struct {
	Environment      string
	BuildEnvironment string
	PreviousRunClean bool
	Settled          bool
	// Successor: this core takes the place of one whose end the desktop saw.
	Successor bool
}

type ViewResult struct {
	Check     connector.FolderCheck
	Restoring bool
}

// ConnectionResume is what Farol does by itself with the saved connection.
type ConnectionResume interface {
	// Launch answers the outcome of its run. An error is the end
	// of the waiting alone.
	Launch(context.Context, ConnectionLaunch) (string, error)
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
	GivesBack() domain.ConnectorRefusal
	// Stop takes a Stop at once and waits for the start under way; Stopped ends
	// it, also after an error.
	Stop(context.Context) error
	Stopped(connector.StopRecord)
	Suspend()
	Wake()
	// View is what the window says about an unknown file mark, and whether Farol
	// is giving the saved connection back by itself.
	View(context.Context) *ViewResult
	Close(context.Context) error
}

// KeyChange is one change of the tunnel and, with a Key, of the saved key, as
// part of saving and connecting.
type KeyChange struct {
	Binding  connector.KeyBinding
	TunnelID string
	Key      *connector.Secret
	Recovery *connector.KeyRecovery
}

// ChangeParams is a change the owner asks for by itself. One that is not Named
// settles whatever is retained; a Named one says which Recovery it settles, or
// none.
type ChangeParams struct {
	TunnelID string
	Key      *connector.Secret
	Named    bool
	Recovery *connector.KeyRecovery
}

// KeyAnswer is what became of one command, with the document as it then stands
// and what can still be settled.
type KeyAnswer struct {
	Status   connector.RecordStatus
	Code     string
	Document *document.Object
	Recovery *connector.KeyRecovery
}

// ConnectionKeys is the owner of the connector key.
type ConnectionKeys interface {
	// Configure makes the change of a caller that holds the reservation and the
	// slot, and runs to its end whatever becomes of ctx.
	Configure(context.Context, KeyChange) KeyAnswer
}

// TunnelAdmission is the code that refuses what was asked of the tunnel, empty
// where it is admitted.
type TunnelAdmission struct {
	Refused string
}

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

// ConnectionBuild names the client pinned to the desktop build, if any.
type ConnectionBuild interface {
	Facts() host.Facts
}

// ConnectionDiscovery probes the bundled client or an isolated host fixture.
type ConnectionDiscovery interface {
	Probe(context.Context, tunnel.Selection) (*tunnel.Probed, error)
}

type SampleHealthResult struct {
	Polling *tunnel.Polling
	Code    string
}

// ConnectionHealth samples the runtime under its open binding.
type ConnectionHealth interface {
	SampleHealth(context.Context, string) *SampleHealthResult
}

type ConnectionPollingParams struct {
	Binding           identity.Binding
	Cycles            *uint64
	Failures          *uint64
	LastSuccessMillis *uint64
}

// ConnectionCounters reads the polling counters of the sampled session.
type ConnectionCounters interface {
	Polling(context.Context, ConnectionPollingParams) (*clientport.ConnectorPolling, error)
}

type CommandedParams struct {
	Answered bool
}

type ConnectionEvents interface {
	Moved()
	Commanded(context.Context, CommandedParams)
}

type SessionEnd interface {
	Ended(bool)
}

type ConnectionReservation interface {
	KeyReservation
	Changing() bool
}

type ConnectionSlot interface {
	Stop() func()
	Busy() bool
}

type EarlierClient interface {
	Earlier() bool
}

type ClientExit interface {
	Left(context.Context) error
}
