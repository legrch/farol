package start

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Start runs one start or repair to its recorded end. Ending ctx withdraws it:
// the owner still records what it sent before it answers. A key change holds
// both admissions and passes a context canceled by its own withdrawal.
func (s *Capability) Start(ctx context.Context, asked capabilityport.ConnectionStart) capabilityport.ConnectionAnswer {
	return s.startFor(ctx, intent(asked))
}

// intent is why this start is made.
func intent(asked capabilityport.ConnectionStart) connector.StartIntent {
	switch {
	case asked.Resume && asked.Repair:
		return connector.RepairAtLaunch
	case asked.Resume:
		return connector.ResumeAtLaunch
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

// startFor runs the start of one intent.
func (s *Capability) startFor(ctx context.Context, intent connector.StartIntent) capabilityport.ConnectionAnswer {
	// Only a recovery with the original binding may skip the Stop revision.
	if !intent.Requestable() {
		return refused(domain.ErrConnectorAuthority)
	}
	// Registered before the reservation is asked: a withdraw from here on
	// cancels this attempt, and its channel waits for the attempt's end.
	run, done, begun := s.begin(ctx)
	if begun {
		defer done()
	}
	ended := s.row(ctx, intent)
	if !begun {
		return ended(refused(domain.ErrConnectorRunning), false)
	}
	outcome := s.admitted(ctx, run, intent)
	outcome.Begun = run.nth
	if intent.Resumes() {
		s.waits(run.nth, outcome.Code)
	}
	return ended(outcome, run.left)
}

// waits keeps the count of an attempt of Farol's own that only waited for an
// earlier client, for Waited to hand over.
func (s *Capability) waits(nth uint64, code string) {
	if code != string(refusedEarlierClient) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.waited = nth
}

// admitted takes the reservation and the slot, unless the caller holds them,
// and runs the start under them.
func (s *Capability) admitted(ctx context.Context, run *attempt, intent connector.StartIntent) capabilityport.ConnectionAnswer {
	if !intent.Reserved() {
		if s.deps.Slot.Busy() {
			return refused(domain.ErrConnectorRunning)
		}
		end, held := s.deps.Reservation.HoldStart(ctx)
		if !held {
			return refused(domain.ErrConnectorAuthority)
		}
		defer end()
		release, claimed := s.deps.Slot.Claim()
		if !claimed {
			return refused(domain.ErrConnectorRunning)
		}
		defer release()
	}
	return run.start(intent)
}

// start is the admitted sequence. The order is the contract.
func (a *attempt) start(intent connector.StartIntent) capabilityport.ConnectionAnswer {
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
	if released && outcome.Status == connector.RecordDone {
		// A write that fails closes the store; the entry then stays.
		_ = a.s.deps.Stops.ForgetReleasedStop(a.kept)
	}
	return outcome
}
