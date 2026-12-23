package connector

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
	// Agent: a native Agent is working.
	Agent bool
	// Running: the connector process runs.
	Running bool
	// Task: a ChatGPT or Codex host task may be using a running connector.
	Task bool
}

// Quiet reports that nothing is running or pending. A running connector is only
// stopped when no task is using it either.
func (w Work) Quiet() bool {
	return !w.PendingEdit && !w.Slot && !w.Editing && !w.Starting && !w.Authority && !w.Agent &&
		!(w.Running && w.Task)
}
