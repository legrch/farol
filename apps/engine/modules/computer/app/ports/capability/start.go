package capability

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
)

// The owners around one start of the connector and its recovery, as their owner
// uses them. Every one is in process. Each bounds its own wait: a start gives
// them a context a cancellation does not end, so that what was dispatched is
// waited for and recorded.

// StartRecords is the settings document's owner as a start uses it. Every
// change is one turn of that owner under the connector rule that decides it.
type StartRecords interface {
	// Current is the document, nil where the settings cannot be shown. It waits
	// for no turn.
	Current(context.Context) *document.Object
	// Withheld reports that nothing is served until the owner's next change.
	Withheld(context.Context) bool
	Stopped(context.Context, connector.Stop, time.Time) Recorded
	Runtime(context.Context, connector.RuntimeObservation, time.Time) Recorded
	Challenge(context.Context, connector.ChallengeRequest, time.Time) Recorded
	CredentialMissing(context.Context) Recorded
	App(context.Context, connector.AppSelection) Recorded
	Client(context.Context, connector.ClientSelection, time.Time) Recorded
}

// StartReservation is the owner of a change of the authority as a start asks
// it. Nothing waits for the reservation.
type StartReservation interface {
	// HoldStart takes it for a connector start; false where another holds it.
	HoldStart(context.Context) (release func(), ok bool)
	// Held reports that somebody holds it now, or that nobody can say: it keeps
	// others out.
	Held(context.Context) bool
	// Stands reports that a hold is known to stand. It is asked of a caller that
	// brings its hold along, so an owner that cannot say answers false.
	Stands(context.Context) bool
}

// StartSlot is the connector's one slot: whoever claims it excludes every other
// start, check and verification. Checks and verifications claim it through
// CheckSlot.
type StartSlot interface {
	// Claim takes it without waiting; false where another task holds it.
	Claim() (release func(), ok bool)
	// Busy reports that somebody holds it now, a check included.
	Busy() bool
	// Claimed reports that it is claimed alone: a caller that holds it so finds
	// nobody beside it, which a check that holds it does not say.
	Claimed() bool
	// EndChecks ends the hold of every check that lasts between its calls. What
	// the owner must never be locked out of asks it: a Stop and a removal.
	EndChecks()
}

// StartStops is the durable record of original stops, which restricts every
// start while one is not over.
type StartStops interface {
	Status(context.Context) (journal.StopLedger, error)
	// ForgetReleasedStop drops the released Stop, which the owner's own start
	// has now connected over.
	ForgetReleasedStop(context.Context) error
}

// StartRevision orders what the lifecycle owner is asked against its Stops: the
// owner's lifetime and the number of its newest Stop.
type StartRevision struct {
	Lifetime string
	Stop     int
}

// CodeStartLimit refuses a start for the number of them made lately: time alone
// helps. A recovery it refuses has already stopped and recorded the lost
// connector: only the new start is not sent. It is no rule's answer of
// domain/connector, whose codes replay what the desktop answered.
const CodeStartLimit = "CONNECTOR_START_LIMIT"

// StartLifecycle is the owner of the processes that execute Computer calls. A
// preparation and a confirmation carry the revision their asker saw last and are
// refused once it is not the current one, so neither speaks over a newer Stop.
type StartLifecycle interface {
	// Revision is the current one.
	Revision(context.Context) (StartRevision, error)
	// Prepare admits the launch contract of that digest. A refused one leaves the
	// stop marker as it is.
	Prepare(ctx context.Context, digest string, seen StartRevision) error
	// HasUnconfirmedStop reports a stop that was asked for and never confirmed.
	HasUnconfirmedStop(context.Context) (bool, error)
	// BeginStop answers the revision of its Stop.
	BeginStop(context.Context) (StartRevision, error)
	WaitForStop(context.Context) error
	ConfirmStop(ctx context.Context, seen StartRevision) error
}

// OpenRequest asks for one connector session.
type OpenRequest struct {
	RequestID, OperationID                  string
	RuntimeID                               string
	ComputerGeneration, ConnectorGeneration uint64
	IntentDigest, ChallengeSHA256           string
	// RecoveryFrom is the closed binding a recovery replaces.
	RecoveryFrom *connector.Binding
}

// Opened is the launch contract of an opened session.
type Opened struct{ LaunchFile, LaunchSHA256 string }

// SessionClosure is the acknowledgement of one close of the session. Closed is
// false where nothing was closed; the rest then says nothing.
type SessionClosure struct {
	Closed  bool
	Binding connector.Binding
	// Recovery is the receipt's own word on what may be opened next.
	Recovery string
	// OperationID names this close and Digest is that of its reply, which the
	// original stop's journal compares.
	OperationID, Digest string
}

// CloseOrder says why a session is closed, and the parent operation id where it
// is closed under an original stop.
type CloseOrder struct {
	Ended              connector.SessionEnd
	OriginalStopParent string
	// ClientGone: the members have left and the tunnel's client is proven
	// gone, so nothing reads the endpoint's files again.
	ClientGone bool
}

// StartSession is the connector session of the Go backend.
type StartSession interface {
	// Open answers a *connector.OpenError where it can say how it ended; any
	// other error may have published.
	Open(context.Context, OpenRequest) (Opened, error)
	// LimitReached reports that an Open would be refused for the number made
	// already, and when one is admitted again: nothing is stopped or written for
	// a start then.
	LimitReached(context.Context) (reopens time.Time, reached bool)
	// Binding is the open session's; false where none is open.
	Binding() (connector.Binding, bool)
	// Last is the open session or the last one closed, from memory.
	Last() connector.Session
	// Close closes the session. Nothing open is no error, but refuses an order
	// under an original stop, with nothing sent. A close of unknown outcome is
	// never sent again.
	Close(context.Context, CloseOrder) (SessionClosure, error)
}

// StartTunnel is the tunnel client as a start runs it.
type StartTunnel interface {
	Probe(context.Context, client.TunnelSelection) (*client.TunnelProbed, error)
	Verify(context.Context, client.TunnelExecutable) error
	Configure(context.Context, client.TunnelConfiguration) error
	Doctor(context.Context, client.TunnelDoctor) error
	Start(context.Context, client.TunnelStart) (*client.TunnelStarted, error)
	Stop() error
	Closing(bool)
	State() client.TunnelState
}

// StartSamples takes one passive sample of the running transport and judges it.
type StartSamples interface {
	// Sample is false where no sample was taken. A backend that cannot be asked,
	// or answers badly, is a sample of unknown verdict.
	Sample(ctx context.Context, runtimeGeneration string) (connector.Verdict, bool)
}

// StartKeys is the private file of the control plane key.
type StartKeys interface {
	// Reference names the saved key for the tunnel client; stored is false where
	// none is saved.
	Reference(context.Context) (reference string, stored bool, err error)
}

// LaunchRecovery is what the launch recovery of the execution fence concluded.
type LaunchRecovery interface {
	// Fence is nil where nothing is concluded.
	Fence() *connector.FenceRecovery
}

// StartDesktop is what only the desktop knows. All but Resources answer from
// memory.
type StartDesktop interface {
	// Closed reports a Quit or an installed update.
	Closed() bool
	AgentActive() bool
	// Configuring reports a configuration request being served.
	Configuring() bool
	// Fresh reports a session that never owned a tunnel an earlier run left.
	Fresh() bool
	LaunchRecovery
	// Resources rechecks the installed image and names where the desktop told
	// its execution resources are.
	Resources(context.Context) (client.TunnelResources, error)
}
