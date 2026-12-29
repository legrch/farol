package start

import (
	"context"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// StartCommand names one start. A key change holds both admissions and
// passes a context canceled by its own withdrawal.
type StartCommand struct{ Intent connector.StartIntent }

// StartResult is its answer.
type StartResult struct{ Outcome }

// Start runs one start to its recorded end.
func (s *Service) Start(ctx context.Context, command StartCommand) (*StartResult, error) {
	// Only a recovery with the original binding may skip the Stop revision.
	if !command.Intent.Requestable() {
		return &StartResult{s.refused(ctx, connector.RefusedAuthority)}, nil
	}
	// Registered before the reservation is asked: a Withdraw from here on
	// cancels this attempt, and its Settled waits for the attempt's end.
	run, done, begun := s.begin(ctx)
	if begun {
		defer done()
	}
	ended := s.row(ctx, command.Intent)
	if !begun {
		return &StartResult{ended(s.refused(ctx, connector.RefusedRunning), false)}, nil
	}
	outcome := s.admitted(ctx, run, command.Intent)
	outcome.Begun = run.nth
	if command.Intent.Resumes() {
		s.waits(run.nth, outcome.Code)
	}
	return &StartResult{ended(outcome, run.left)}, nil
}

// waits keeps the count of an attempt of Farol's own that only waited for an
// earlier client, for Waited to hand over.
func (s *Service) waits(nth uint64, code string) {
	if code != string(refusedEarlierClient) {
		return
	}
	s.mu.lock()
	defer s.mu.unlock()
	s.waited = nth
}

// WaitedCommand takes what an attempt of Farol's own left to settle.
type WaitedCommand struct{}

// WaitedResult is the Begun of a resume's start or a recovery that only waited
// for an earlier client, 0 where there was none since the last command.
type WaitedResult struct{ Begun uint64 }

// Waited hands it over once. Such an attempt answered nobody who could stop
// anything, and the Stop it is owed is another's.
func (s *Service) Waited(context.Context, WaitedCommand) (*WaitedResult, error) {
	s.mu.lock()
	defer s.mu.unlock()
	begun := s.waited
	s.waited = 0
	return &WaitedResult{Begun: begun}, nil
}

// admitted takes the reservation and the slot, unless the caller holds them,
// and runs the start under them.
func (s *Service) admitted(ctx context.Context, run *attempt, intent connector.StartIntent) Outcome {
	if !intent.Reserved() {
		if s.deps.Slot.Busy() {
			return s.refused(ctx, connector.RefusedRunning)
		}
		end, held := s.deps.Reservation.HoldStart(ctx)
		if !held {
			return s.refused(ctx, connector.RefusedAuthority)
		}
		defer end()
		release, claimed := s.deps.Slot.Claim()
		if !claimed {
			return s.refused(ctx, connector.RefusedRunning)
		}
		defer release()
	}
	return run.start(intent)
}

// start is the admitted sequence. The order is the contract.
func (a *attempt) start(intent connector.StartIntent) Outcome {
	released, refusal := a.checkStops(intent)
	if refusal.Status != 0 {
		return refusal
	}
	if refusal := a.admit(intent); refusal.Status != 0 {
		return refusal
	}
	if refusal := a.checkLimit(intent); refusal.Status != 0 {
		return refusal
	}
	if refusal := a.endSession(intent); refusal.Status != 0 {
		return refusal
	}
	if refusal := a.publishStop(intent); refusal.Status != 0 {
		return refusal
	}
	outcome := a.startClient(intent)
	if released && outcome.Status == Done {
		// A write that fails closes the store; the entry then stays.
		_ = a.s.deps.Stops.ForgetReleasedStop(a.kept)
	}
	return outcome
}
