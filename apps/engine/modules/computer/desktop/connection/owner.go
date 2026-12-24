// Package connection is the desktop route of the connector's life, and what
// composes its owner with the owners of the starts, of what Farol does by itself
// and of the key.
package connection

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	custody "github.com/legrch/farol/apps/engine/modules/computer/app/services/custody"
	resume "github.com/legrch/farol/apps/engine/modules/computer/app/services/resume"
	start "github.com/legrch/farol/apps/engine/modules/computer/app/services/start"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Starts is the owner of the connector's starts and stops.
type Starts struct{ Owner *start.Service }

var _ capability.ConnectionStarts = Starts{}

// State answers from memory. One that does not answer is taken as open.
func (s Starts) State() capability.ConnectionState {
	held, err := s.Owner.State(context.Background(), start.StateQuery{})
	if err != nil {
		return capability.ConnectionState{Unresolved: true}
	}
	return capability.ConnectionState{Running: held.Running, Unresolved: held.Unresolved, Starting: held.Starting,
		Recovering: held.Recovering,
		Runtime:    held.RuntimeGeneration, Session: held.Session, KeepsStopping: held.KeepsStopping, Restarts: held.Restarts}
}

func answered(outcome start.Outcome) capability.ConnectionAnswer {
	answer := capability.ConnectionAnswer{Status: outcome.Status, Code: outcome.Code, RetryAt: outcome.RetryAt, Begun: outcome.Begun, Gone: outcome.Gone}
	if attempt := outcome.Attempt; attempt != nil {
		answer.Attempt = &capability.ConnectionAttempt{RequestID: attempt.RequestID, OperationID: attempt.OperationID, Unknown: attempt.Unknown}
	}
	if evidence := outcome.Evidence; evidence != nil {
		answer.Evidence = &capability.ConnectionEvidence{RuntimeGeneration: evidence.RuntimeGeneration,
			ComputerGeneration: evidence.ComputerGeneration, BuildID: evidence.BuildID}
	}
	return answer
}

// lost is an owner that answered nothing: no answer says nothing about what was
// sent.
func lost(code connector.Refusal) capability.ConnectionAnswer {
	return capability.ConnectionAnswer{Status: capability.RecordUnknown, Code: string(code)}
}

// Start runs one start or repair.
func (s Starts) Start(ctx context.Context, asked capability.ConnectionStart) capability.ConnectionAnswer {
	result, err := s.Owner.Start(ctx, start.StartCommand{Repair: asked.Repair, Held: asked.Held, Change: asked.Change})
	if err != nil {
		return lost(connector.RefusedUnknown)
	}
	return answered(result.Outcome)
}

// Stop is the ordinary Stop.
func (s Starts) Stop(ctx context.Context, asked capability.ConnectionStop) capability.ConnectionStopped {
	result, err := s.Owner.Stop(ctx, start.StopCommand(asked))
	if err != nil {
		return capability.ConnectionStopped{ConnectionAnswer: lost(connector.RefusedStopUnconfirmed)}
	}
	return capability.ConnectionStopped{ConnectionAnswer: answered(result.Outcome), Left: result.Left}
}

// Launched ends the launch. It changes the owner's memory alone.
func (s Starts) Launched() { _, _ = s.Owner.Launched(context.Background(), start.LaunchedCommand{}) }

// Inherit counts what the cores before this one started. It changes the owner's
// memory alone.
func (s Starts) Inherit(restarts connector.Restarts, successor bool) {
	_, _ = s.Owner.Inherit(context.Background(), start.InheritCommand{Restarts: restarts, Successor: successor})
}

// Waited takes what a resume's start left to settle.
func (s Starts) Waited() uint64 {
	result, err := s.Owner.Waited(context.Background(), start.WaitedCommand{})
	if err != nil {
		return 0
	}
	return result.Begun
}

// Observe checks the transport once.
func (s Starts) Observe(ctx context.Context) []capability.ConnectionReport {
	seen, err := s.Owner.Observe(ctx, start.ObserveCommand{})
	if err != nil {
		return nil
	}
	reports := make([]capability.ConnectionReport, 0, len(seen.Reports))
	for _, report := range seen.Reports {
		reports = append(reports, capability.ConnectionReport(report))
	}
	return reports
}

var events = map[capability.ConnectionEvent]start.Signal{
	capability.ConnectionSuspended: start.Suspended, capability.ConnectionResumed: start.Resumed,
	capability.ConnectionChanging: start.Invalidated, capability.ConnectionStopping: start.Suppressed,
	capability.ConnectionClosed: start.Closed, capability.ConnectionAbandoned: start.Abandoned,
}

// Signal passes one event to the supervision, which refuses none.
func (s Starts) Signal(ctx context.Context, event capability.ConnectionEvent) {
	_, _ = s.Owner.Signal(ctx, start.SignalCommand{Signal: events[event]})
}

// Resume is the owner of what Farol does by itself with the connection.
type Resume struct{ Owner *resume.Service }

var _ capability.ConnectionResume = Resume{}

// Launch runs the launch's own resume.
func (r Resume) Launch(ctx context.Context, launch capability.ConnectionLaunch) (string, error) {
	result, err := r.Owner.Launch(ctx, resume.LaunchCommand(launch))
	if err != nil {
		return "", err
	}
	return string(result.Outcome), nil
}

// CalledOff gives a drained connection back.
func (r Resume) CalledOff(ctx context.Context, drain capability.ConnectionDrain) (string, error) {
	result, err := r.Owner.CalledOff(ctx, resume.CalledOffCommand(drain))
	if err != nil {
		return "", err
	}
	return string(result.Outcome), nil
}

// The calls below change the owner's memory alone and answer no error.

// Answered looks again after a command.
func (r Resume) Answered() {
	_, _ = r.Owner.Answered(context.Background(), resume.AnsweredCommand{})
}

// Supersede leaves the connector of this launch to the owner.
func (r Resume) Supersede() {
	_, _ = r.Owner.Supersede(context.Background(), resume.SupersedeCommand{})
}

// Started says that the owner's own start was not refused.
func (r Resume) Started(ctx context.Context) {
	_, _ = r.Owner.Started(ctx, resume.StartedCommand{})
}

// Ended says that a stop for a change was confirmed.
func (r Resume) Ended(live bool) {
	_, _ = r.Owner.Ended(context.Background(), resume.EndedCommand{Live: live})
}

// GivesBack takes that up for one start. An owner that does not answer gives
// nothing back.
func (r Resume) GivesBack() connector.Refusal {
	result, err := r.Owner.GivesBack(context.Background(), resume.GivesBackCommand{})
	if err != nil {
		return connector.RefusedStart
	}
	return result.Refusal
}

// Stopped ends one Stop.
func (r Resume) Stopped(record capability.StopRecord) {
	_, _ = r.Owner.Stopped(context.Background(), resume.StoppedCommand{Record: record})
}

// Suspend holds every run until Wake.
func (r Resume) Suspend() { _, _ = r.Owner.Suspend(context.Background(), resume.SuspendCommand{}) }

// Wake lets them go on.
func (r Resume) Wake() { _, _ = r.Owner.Wake(context.Background(), resume.WakeCommand{}) }

// Stop takes a Stop at once.
func (r Resume) Stop(ctx context.Context) error {
	_, err := r.Owner.Stop(ctx, resume.StopCommand{})
	return err
}

// View is what the window says about a file mark and the saved connection. A
// mark that cannot be told is shown as failed, with its ordinary action, and
// nothing is then said to be restored.
func (r Resume) View(ctx context.Context) (connector.FolderCheck, bool) {
	seen, err := r.Owner.View(ctx, resume.ViewQuery{})
	if err != nil {
		return connector.FailedFolder, false
	}
	return seen.Check, seen.Restoring
}

// Close ends every run.
func (r Resume) Close(ctx context.Context) error {
	_, err := r.Owner.Close(ctx, resume.CloseCommand{})
	return err
}

// Keys is the owner of the connector key.
type Keys struct{ Custody *custody.Service }

var _ capability.ConnectionKeys = Keys{}

// Configure makes the key change of saving and connecting, whose caller holds
// the reservation and the slot.
func (k Keys) Configure(ctx context.Context, change capability.KeyChange) capability.KeyAnswer {
	command := custody.ConfigureCommand{TunnelID: change.TunnelID, Key: change.Key, Setup: &custody.Setup{}, Held: true}
	if named := change.Recovery; named != nil {
		command.Setup.Recovery = &custody.Recovery{Generation: named.Generation, Revision: named.Revision, TunnelID: named.TunnelID}
	}
	result, err := k.Custody.Configure(ctx, command)
	if err != nil {
		return capability.KeyAnswer{Status: capability.RecordUnknown, Code: "CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN"}
	}
	answer := capability.KeyAnswer{Status: result.Status, Code: result.Code}
	if held := result.Recovery; held != nil {
		answer.Recovery = &capability.KeyRecovery{Generation: held.Generation, Revision: held.Revision, TunnelID: held.TunnelID}
	}
	return answer
}
