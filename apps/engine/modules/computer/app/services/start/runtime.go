package start

import (
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// unreachable records a step that failed in a known way. A step that a
// withdrawal overtook and that did nothing says nothing about the runtime.
func (a *attempt) unreachable(runtime connector.Attempt, phase string, refusal connector.Refusal) Outcome {
	if !a.permitted() {
		return a.withdrawn()
	}
	runtime.Phase = phase
	if recorded := a.record(connector.RuntimeUnreachable, runtime.Generation(), runtime.ComputerGeneration); recorded.Status != connector.RecordDone {
		return a.unrecorded(recorded)
	}
	return a.gone(refusal)
}

// observeClient records what the tunnel reported.
func (a *attempt) observeClient(runtime connector.Attempt, started *client.TunnelStarted, err error) Outcome {
	deps := a.s.deps
	computer := runtime.ComputerGeneration
	// A withdrawn start that did not end ready records nothing, however its end
	// was told: the Stop that withdrew the start decides closure. The tunnel
	// owner holds what it spawned until the process ends, when the anchor ends
	// its group, and an unconfirmed Stop stays in the lifecycle's record.
	ready := err == nil && started != nil && started.Outcome == client.TunnelReady
	if !ready && !a.permitted() {
		return a.withdrawn()
	}
	if err != nil && !a.sent {
		return a.unreachable(runtime, "start", connector.RefusedStart)
	}
	if err != nil || started == nil {
		running := deps.Tunnel.State().RuntimeGeneration
		if running == "" {
			runtime.Phase = "start"
			running = runtime.Generation()
		}
		started = &client.TunnelStarted{Outcome: client.TunnelUnknown, RuntimeGeneration: running}
	}
	outcome := connector.ClassifyStart(connector.StartFault{
		Stage: connector.StageObserved, Observed: connector.RuntimeState(started.Outcome),
	})
	recorded := a.record(outcome.Runtime, started.RuntimeGeneration, computer)
	if outcome.Runtime == connector.RuntimeUnknown {
		if earlierClient(err) {
			return a.unknown(refusedEarlierClient)
		}
		return a.unknown(connector.RefusedUnknown)
	}
	if recorded.Status != connector.RecordDone {
		return a.unrecorded(recorded)
	}
	// A refusal of an observed client is of one that ended: its owner tells
	// unreachable only with the end of its group proven.
	if outcome.Refusal != "" {
		return a.gone(outcome.Refusal)
	}
	return a.keep(Evidence{RuntimeGeneration: started.RuntimeGeneration, ComputerGeneration: computer, BuildID: deps.BuildID})
}

// keep carries the owner's ChatGPT app choice into the restarted generation and
// answers the ready runtime.
func (a *attempt) keep(evidence Evidence) Outcome {
	s := a.s
	// The result above is kept, but a withdrawn start is not answered as ready.
	if !a.permitted() {
		return a.withdrawn()
	}
	if held, _, shown := s.held(a.kept); shown {
		if selection := connector.RestartedApp(held); selection != nil {
			if !a.permitted() {
				return a.withdrawn()
			}
			if recorded := a.note(s.deps.Records.App(a.kept, *selection)); recorded.Status != connector.RecordDone {
				return a.unrecorded(recorded)
			}
		}
	}
	answer := s.answer(a.kept, connector.RecordDone, "")
	answer.Evidence = &evidence
	return answer
}
