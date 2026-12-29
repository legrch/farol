package connector

// StopPurpose is why a stopped connector is published.
type StopPurpose string

const (
	StopRequested StopPurpose = "stop"
	StopForUpdate StopPurpose = "update"
)

// drainedForUpdate marks a runtime an update drained, which alone may be
// resumed although it is not ready.
const drainedForUpdate = "CONNECTOR_UPDATE_DRAINED"

// Stop describes one stopped publication.
type Stop struct {
	// Refusal is why the saved client cannot resume, empty when it can.
	Refusal Refusal     `json:"refusal,omitempty"`
	Purpose StopPurpose `json:"purpose"`
	// Revision, when present, is the only document this publication may follow.
	Revision *uint64 `json:"revision,omitempty"`
}

// PublishStop withdraws the live records of a stopped connector. After a known
// update drain it keeps only an unreachable, generation-bound resume intent:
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
	if runtime := connector.Runtime; stop.Purpose == StopForUpdate && stop.Refusal == "" &&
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
		reason := drainedForUpdate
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

// Drain is a connector an update drained while this session had it running.
type Drain struct {
	WasRunning bool `json:"wasRunning"`
	// Before is the document before the drain, Stopped the one it published.
	Before  Restorable `json:"before"`
	Stopped Restorable `json:"stopped"`
}

// Recorded reports a confirmed drain of a ready connector with nothing unknown
// and nothing pending: the only thing an abandoned update may restore.
func (d Drain) Recorded() bool {
	before, stopped := d.Before.Settings, d.Stopped.Settings
	prior, runtime := before.Connector.Runtime, stopped.Connector.Runtime
	return d.WasRunning && prior != nil && prior.State == RuntimeReady &&
		prior.ConnectorGeneration == before.Connector.Generation &&
		prior.ComputerGeneration == before.Computer.Generation &&
		!before.Connect.OutcomeUnknown && !d.Before.ComputerUnknown && !d.Before.PendingEdit &&
		stopped.Revision == before.Revision+1 && drained(stopped) &&
		runtime != nil && runtime.State == RuntimeUnreachable &&
		runtime.RuntimeGeneration == prior.RuntimeGeneration && runtime.BuildID == prior.BuildID &&
		runtime.ConnectorGeneration == prior.ConnectorGeneration &&
		runtime.ComputerGeneration == prior.ComputerGeneration
}

// Resumes reports that the recorded drain is still the current document, so
// releasing the update may start the connector again. Any later write wins.
func (d Drain) Resumes(current Restorable) bool {
	if !d.Recorded() {
		return false
	}
	settings := current.Settings
	runtime := settings.Connector.Runtime
	return settings.Revision == d.Stopped.Settings.Revision && drained(settings) &&
		!settings.Connect.OutcomeUnknown && !current.ComputerUnknown &&
		runtime != nil && runtime.State == RuntimeUnreachable &&
		runtime.RuntimeGeneration == d.Stopped.Settings.Connector.Runtime.RuntimeGeneration &&
		runtime.ConnectorGeneration == settings.Connector.Generation &&
		runtime.ComputerGeneration == settings.Computer.Generation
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
