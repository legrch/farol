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

// observeClient records what the tunnel reported before publishing a challenge.
func (a *attempt) observeClient(runtime connector.Attempt, started *client.TunnelStarted, err error, challenge string) Outcome {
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
	return a.challenge(Evidence{RuntimeGeneration: started.RuntimeGeneration, ComputerGeneration: computer, BuildID: deps.BuildID}, challenge)
}

// challenge publishes the ready client's challenge. If the publication fails,
// closure must be confirmed before the failure can be reported as known.
func (a *attempt) challenge(evidence Evidence, challenge string) Outcome {
	s, deps := a.s, a.s.deps
	// The result above is kept, but a withdrawn start publishes no challenge.
	if !a.permitted() {
		return a.withdrawn()
	}
	challenged := a.note(deps.Records.Challenge(a.kept, connector.ChallengeRequest{
		Challenge: challenge, RuntimeGeneration: evidence.RuntimeGeneration,
		ComputerGeneration: evidence.ComputerGeneration, BuildID: evidence.BuildID,
	}, deps.Now()))
	if challenged.Status != connector.RecordDone {
		switch _, end := s.halt(a.ctx, connector.EndedByLoss, &a.seen); end {
		case haltConfirmed:
		case haltYielded:
			return a.withdrawn()
		default:
			return a.unknown(end.unconfirmed())
		}
		withdrawn := a.note(deps.Records.Stopped(a.kept, connector.Stop{Purpose: connector.StopRequested}, deps.Now()))
		if withdrawn.Status != connector.RecordDone {
			return a.unrecorded(challenged)
		}
		return a.failed(challenged)
	}
	return a.keep(evidence)
}

// keep carries the owner's ChatGPT app choice into the restarted generation and
// answers the ready runtime.
func (a *attempt) keep(evidence Evidence) Outcome {
	s := a.s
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
	answer := s.answer(a.kept, Done, "")
	answer.Evidence = &evidence
	return answer
}
