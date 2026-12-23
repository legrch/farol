package client

import "context"

// The tunnel port: the one tunnel-client process of a backend, as a later
// service selects, starts, observes and stops it. Its refusals are classified
// failures that carry the connector's codes; a failure of kind Unknown may
// have had its effect and is never replayed.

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
}

// TunnelOutcome is what one start is known to have come to.
type TunnelOutcome string

const (
	TunnelReady       TunnelOutcome = "ready"
	TunnelUnreachable TunnelOutcome = "unreachable"
	TunnelUnknown     TunnelOutcome = "outcome_unknown"
)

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
// that an unknown effect now forbids Start and Stop.
type TunnelState struct {
	Running, Unresolved bool
	RuntimeGeneration   string
	Exit                *TunnelExit
}

// Tunnel owns at most one tunnel-client process.
type Tunnel interface {
	// Start starts the tunnel and waits for it to become ready. A returned
	// result is the outcome of this or of the one unresolved start; a
	// returned error is a refusal, or an interrupted wait that leaves the
	// tunnel running until Stop.
	Start(context.Context, TunnelStart) (*TunnelStarted, error)
	// Stop ends the owned process group and reports success only when the
	// group is proven gone. It is bounded and takes no cancellation: an end
	// once begun is finished.
	Stop() error
	State() TunnelState
	// Ready is one readiness probe of the running tunnel.
	Ready(context.Context) bool
}
