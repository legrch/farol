package client

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

// The tunnel port: the one tunnel-client process of a backend, as a later
// service selects, starts, observes and stops it. Its refusals are classified
// failures that carry the connector's codes; a failure of kind Unknown may
// have had its effect and is never replayed.

// ErrStopAsked is what a Check refuses with when a Stop was asked after the
// call. A start that waits for readiness then lets the Stop answer it.
var ErrStopAsked = errors.New("connector: a Stop was asked")

// TunnelExecutable is the selected tunnel-client file and the digest it was
// selected by.
type TunnelExecutable struct{ Path, SHA256 string }

// TunnelStart names one exact start. Check re-observes the caller's admission
// before the start and between the steps of the readiness wait; it must not
// block or call back into the tunnel.
type TunnelStart struct {
	Executable                              TunnelExecutable
	ConnectorGeneration, ComputerGeneration uint64
	BuildID, LaunchContractSHA256           string
	Check                                   func(context.Context) error
	// Wait is asked as long as Start waits for an earlier client's lock, so
	// that the start's own withdrawal ends the wait: Confirm is asked once.
	// Nil asks nothing.
	Wait func(context.Context) error
	// Recheck confirms the app's execution resources again. It is asked after that
	// wait, right before the spawn: an error spawns nothing. Nil asks nothing.
	Recheck func(context.Context) error
	// Confirm is asked once, after everything else, right before the spawn. It
	// may wait for the caller's yes. Nil asks nothing.
	Confirm func(context.Context) error
}

// TunnelMCP names the MCP command the configured client runs: the program, the
// name of its command and the launch contract file.
type TunnelMCP struct{ Program, Command, LaunchContract string }

// TunnelResources is where the running app has what the desktop told of its
// execution resources. A start goes on only while they are confirmed and in
// place.
type TunnelResources struct{ Executable, Directory string }

// TunnelConfiguration writes the client's one profile. CredentialReference is
// the absolute file: reference to the key; the key itself never passes here.
type TunnelConfiguration struct {
	Executable                    TunnelExecutable
	TunnelID, CredentialReference string
	MCP                           TunnelMCP
	Check                         func(context.Context) error
	// Confirm is TunnelStart's, asked right before the write.
	Confirm func(context.Context) error
}

// TunnelDoctor checks the written profile.
type TunnelDoctor struct {
	Executable TunnelExecutable
	Check      func(context.Context) error
}

// TunnelHealth is one passive health read of the running tunnel. A nil
// Snapshot is a read that gave nothing; ExpectedInstanceID is the instance the
// first read of this tunnel named. It is never authority.
type TunnelHealth struct {
	RuntimeGeneration, ExpectedInstanceID string
	Snapshot                              *domain.ConnectionHealthSnapshot
}

// TunnelOutcome is what one start is known to have come to.
type TunnelOutcome string

const (
	TunnelReady       TunnelOutcome = "ready"
	TunnelUnreachable TunnelOutcome = "unreachable"
	TunnelUnknown     TunnelOutcome = "outcome_unknown"
)

// TunnelEarlierClient is the unknown answer of a start or a Stop where a client
// this process does not own holds the client's lock, and only that keeps the
// answer from being known.
const TunnelEarlierClient = "CONNECTOR_EARLIER_CLIENT_ENDING"

// The codes of a start that did not become ready.
const (
	TunnelStartFailed      = "CONNECTOR_START_FAILED"
	TunnelExitedEarly      = "CONNECTOR_EXITED_BEFORE_READY"
	TunnelUnobserved       = "CONNECTOR_TUNNEL_OBSERVATION_UNKNOWN"
	TunnelReadinessTimeout = "CONNECTOR_READINESS_TIMEOUT"
)

// TunnelStarted is the result of one start. HealthURL is set only when ready,
// Code only otherwise.
type TunnelStarted struct {
	Outcome                            TunnelOutcome
	RuntimeGeneration, HealthURL, Code string
}

// TunnelExit is what was observed about the end of the tunnel-client itself.
// The zero value says that its end is unknown. An exited client has a Code or
// a Signal name. It is not a statement about the rest of its process group.
type TunnelExit struct {
	Exited bool
	Code   *int
	Signal string
}

// TunnelState is a detached observation. Running covers an owned tunnel that
// no Stop has settled and a start whose outcome is unknown; Unresolved says
// that an unknown effect now forbids Configure, Start and Stop.
type TunnelState struct {
	Running, Unresolved bool
	RuntimeGeneration   string
	Exit                *TunnelExit
}

// TunnelSelection names a file the owner picked. Expected, when set, is the
// discovery the pick came from, which the file must still match.
type TunnelSelection struct {
	Path     string
	Expected *TunnelExecutable
}

// TunnelProbed is a client that has the command surface the connector uses.
type TunnelProbed struct {
	Executable TunnelExecutable
	Version    string
}

// TunnelPolling is one read of the running tunnel's own poll counters. A nil
// number was not reported. It is never authority.
type TunnelPolling struct {
	RuntimeGeneration                 string
	Cycles, Errors, LastSuccessMillis *uint64
}

// The phases, sources and events of a tunnel's lifecycle reports.
const (
	TunnelStartup = "startup"
	TunnelActive  = "active"
	TunnelClosing = "closing"

	TunnelClientSource = "connector-tunnel"
	TunnelAnchorSource = "connector-anchor"
)

// TunnelReport is one content-free diagnostic of one tunnel's lifetime. Each
// source and event is reported once per tunnel. It changes nothing.
type TunnelReport struct {
	Source, Event, Code string
	Unknown             bool
	Phase               string
	RuntimeGeneration   string
	ExitCode            *int
	Signal              string
	Forced              bool
}

// Tunnel owns at most one tunnel-client process. A configuration and a start
// never run beside each other: the second is refused, not queued.
type Tunnel interface {
	// Probe asks a picked file for its version and command surface. It starts
	// no tunnel.
	Probe(context.Context, TunnelSelection) (*TunnelProbed, error)
	// Verify confirms that the executable is still the selected file.
	Verify(context.Context, TunnelExecutable) error
	// Configure writes the profile once, and is refused while a tunnel is owned
	// or a start is unresolved. After an unknown outcome neither a
	// configuration nor a start is run again.
	Configure(context.Context, TunnelConfiguration) error
	Doctor(context.Context, TunnelDoctor) error
	// Start starts the tunnel and waits for it to become ready. A returned
	// result is the outcome of this or of the one unresolved start; a
	// returned error is a refusal, or an interrupted wait that leaves the
	// tunnel running until Stop.
	Start(context.Context, TunnelStart) (*TunnelStarted, error)
	// Stop ends the owned process group and reports success only when the
	// group is proven gone and the client's lock is free: a client this owner
	// does not own may hold it, which is waited for and never ended. It is
	// bounded and takes no cancellation: an end once begun is finished. It does
	// not wait for a preparation: a start that has spawned nothing is withdrawn
	// and never spawns.
	Stop() error
	// Left proves that no client of an earlier owner runs: it takes the lock each
	// client holds and lets it go. It waits for that lock as Start does and
	// signals nothing; while another holds it the answer is an unknown failure.
	Left(context.Context) error
	// Shutdown is the owner's own close. It ends what Stop left unconfirmed.
	Shutdown() error
	State() TunnelState
	// Ready is one readiness probe of the running tunnel.
	Ready(context.Context) bool
	// Health is nil while there is no running tunnel whose instance is known.
	Health(context.Context) *TunnelHealth
	// Polling is nil while there is no running tunnel.
	Polling(context.Context) *TunnelPolling
	// Closing announces, with true, that the desktop is about to stop an active
	// tunnel, whose end may be seen before Stop is asked. With false the stop
	// did not happen: what was reported meanwhile stays unconfirmed. It gives
	// no admission and ends nothing.
	Closing(bool)
}
