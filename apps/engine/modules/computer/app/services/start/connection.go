package start

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Connection is the connector's start owner as the connection asks it: its
// starts and stops.
type Connection struct{ Owner *Service }

var _ capability.ConnectionStarts = Connection{}

// State answers from memory. One that does not answer is taken as open.
func (s Connection) State() connector.Process {
	held, err := s.Owner.State(context.Background(), StateQuery{})
	if err != nil {
		return connector.Process{Unresolved: true, Unrecorded: true}
	}
	return connector.Process{Running: held.Running, Ended: held.Ended, Unresolved: held.Unresolved, Unrecorded: held.Unrecorded, Starting: held.Starting,
		Recovering: held.Recovering,
		Runtime:    held.RuntimeGeneration, Session: held.Session, KeepsStopping: held.KeepsStopping, Restarts: held.Restarts}
}

func answered(outcome Outcome) capability.ConnectionAnswer {
	answer := capability.ConnectionAnswer{Status: outcome.Status, Code: outcome.Code, RetryAt: outcome.RetryAt, Begun: outcome.Begun, Gone: outcome.Gone}
	if attempt := outcome.Attempt; attempt != nil {
		answer.Attempt = &connection.Attempt{RequestID: attempt.RequestID, OperationID: attempt.OperationID, Unknown: attempt.Unknown}
	}
	if evidence := outcome.Evidence; evidence != nil {
		answer.Evidence = &connection.Evidence{RuntimeGeneration: evidence.RuntimeGeneration,
			ComputerGeneration: evidence.ComputerGeneration, BuildID: evidence.BuildID}
	}
	return answer
}

// silent is an owner that answered nothing: no answer says nothing about what was
// sent.
func silent(code connector.Refusal) capability.ConnectionAnswer {
	return capability.ConnectionAnswer{Status: connector.RecordUnknown, Code: string(code)}
}

// Start runs one start or repair.
func (s Connection) Start(ctx context.Context, asked capability.ConnectionStart) capability.ConnectionAnswer {
	result, err := s.Owner.Start(ctx, StartCommand{Intent: connectionIntent(asked)})
	if err != nil {
		return silent(connector.RefusedUnknown)
	}
	return answered(result.Outcome)
}

func connectionIntent(asked capability.ConnectionStart) connector.StartIntent {
	switch {
	case asked.Held && asked.Repair:
		return connector.RepairWithKey
	case asked.Held:
		return connector.StartWithKey
	case asked.Change && asked.Repair:
		return connector.RepairAfterChange
	case asked.Change:
		return connector.StartAfterChange
	case asked.Repair:
		return connector.RepairByOwner
	default:
		return connector.StartByOwner
	}
}

// Stop is the ordinary Stop.
func (s Connection) Stop(ctx context.Context, asked capability.ConnectionStop) capability.ConnectionStopped {
	result, err := s.Owner.Stop(ctx, StopCommand(asked))
	if err != nil {
		return capability.ConnectionStopped{ConnectionAnswer: silent(connector.RefusedStopUnconfirmed)}
	}
	return capability.ConnectionStopped{ConnectionAnswer: answered(result.Outcome), Left: result.Left}
}

// Launched ends the launch. It changes the owner's memory alone.
func (s Connection) Launched() { _, _ = s.Owner.Launched(context.Background(), LaunchedCommand{}) }

// Inherit counts what the cores before this one started. It changes the owner's
// memory alone.
func (s Connection) Inherit(restarts connector.Restarts, successor bool) {
	_, _ = s.Owner.Inherit(context.Background(), InheritCommand{Restarts: restarts, Successor: successor})
}

// Waited takes what a resume's start left to settle.
func (s Connection) Waited() uint64 {
	result, err := s.Owner.Waited(context.Background(), WaitedCommand{})
	if err != nil {
		return 0
	}
	return result.Begun
}

// Observe checks the transport once.
func (s Connection) Observe(ctx context.Context) []connection.Report {
	seen, err := s.Owner.Observe(ctx, ObserveCommand{})
	if err != nil {
		return nil
	}
	reports := make([]connection.Report, 0, len(seen.Reports))
	for _, report := range seen.Reports {
		reports = append(reports, connection.Report(report))
	}
	return reports
}

var events = map[capability.ConnectionEvent]Signal{
	capability.ConnectionSuspended: Suspended, capability.ConnectionResumed: Resumed,
	capability.ConnectionChanging: Invalidated, capability.ConnectionStopping: Suppressed,
	capability.ConnectionClosed: Closed, capability.ConnectionAbandoned: Abandoned,
}

// Signal passes one event to the supervision, which refuses none.
func (s Connection) Signal(ctx context.Context, event capability.ConnectionEvent) {
	_, _ = s.Owner.Signal(ctx, SignalCommand{Signal: events[event]})
}
