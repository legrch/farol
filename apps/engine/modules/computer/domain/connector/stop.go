package connector

// StopPurpose is why a stopped connector is published.
type StopPurpose string

const (
	StopRequested       StopPurpose = "stop"
	StopForVerification StopPurpose = "update"
)

// drainedForVerification marks a runtime a folder check drained, which alone may be
// resumed although it is not ready.
const drainedForVerification = "CONNECTOR_UPDATE_DRAINED"

// Stop describes one stopped publication.
type Stop struct {
	// Refusal is why the saved client cannot resume, empty when it can.
	Refusal Refusal     `json:"refusal,omitempty"`
	Purpose StopPurpose `json:"purpose"`
	// Revision, when present, is the only document this publication may follow.
	Revision *uint64 `json:"revision,omitempty"`
}

// PublishStop withdraws the live records of a stopped connector. After a known
// folder check it keeps only an unreachable, generation-bound resume intent:
// never readiness or a proof, and never over an unknown outcome.
func PublishStop(settings Settings, stop Stop, now string) (Delta, error) {
	if stop.Revision != nil && settings.Revision != *stop.Revision {
		return Delta{}, RefusedAuthority
	}
	if settings.Uncertain() {
		return Delta{}, RefusedUnknown
	}
	connector := settings.Connector
	if connector.Runtime == nil && connector.Challenge == nil && connector.Attachment == nil && stop.Refusal == "" {
		return Delta{}, nil
	}
	next := settings
	next.Revision++
	next.Connector = withdrawn(connector)
	if runtime := connector.Runtime; stop.Purpose == StopForVerification && stop.Refusal == "" &&
		runtime != nil && runtime.State == RuntimeReady &&
		runtime.ConnectorGeneration == connector.Generation &&
		runtime.ComputerGeneration == settings.Computer.Generation &&
		!settings.Connect.OutcomeUnknown {
		drained := *runtime
		drained.State, drained.ObservedAt = RuntimeUnreachable, now
		next.Connector.Runtime = &drained
	}
	action := ""
	if stop.Refusal != "" {
		action = "Choose the tunnel-client executable again before reconnecting."
	}
	next.Connect = pendingReadiness(settings.Connect, next.Connector, action)
	if next.Connector.Runtime != nil {
		reason := drainedForVerification
		next.Connect.Unavailable = &reason
	} else if stop.Refusal != "" {
		reason := string(stop.Refusal)
		next.Connect.Unavailable = &reason
	}
	return Apply(settings, next, false)
}

// Settle is the stop of a connector whose saved runtime is of unknown outcome,
// for a caller that knows that the tunnel client of that start has ended. It
// withdraws the live records and leaves the readiness pending: it proves no
// readiness and leaves nothing to resume. A runtime that is not unknown changes
// nothing.
//
// The unknown flag stays only where a pending app check holds it, since the end
// of a process says nothing about a Send. No other cause can be under an unknown
// runtime: BeginCredential refuses over one, and no write moves a runtime under
// an older flag that no pending check holds.
func Settle(settings Settings) (Delta, error) {
	connector := settings.Connector
	if !connector.runtimeUnknown() {
		return Delta{}, nil
	}
	next := settings
	next.Revision++
	next.Connector = withdrawn(connector)
	next.Connect = pendingReadiness(settings.Connect, next.Connector, "")
	next.Connect.OutcomeUnknown = connector.AppPending()
	// Not through Apply, which refuses every write over an unknown outcome.
	return diff(settings, next), nil
}

// Work is what else holds the Computer when Farol wants the connector for work
// of its own.
type Work struct {
	// PendingEdit: a workspace edit is not yet delivered.
	PendingEdit bool
	// Slot: another connector operation holds the connector.
	Slot bool
	// Editing: a workspace change is reserved.
	Editing bool
	// Starting: a connector start is under way.
	Starting bool
	// Authority: a change of the Computer's authority holds its reservation.
	Authority bool
	// Running: the connector process runs.
	Running bool
	// Task: a ChatGPT or Codex host task may be using a running connector.
	Task bool
}

// Quiet reports that nothing is running or pending. A running connector is only
// stopped when no task is using it either.
func (w Work) Quiet() bool {
	return !w.PendingEdit && !w.Slot && !w.Editing && !w.Starting && !w.Authority &&
		!(w.Running && w.Task)
}
