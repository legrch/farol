package connection

import (
	"context"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
	"github.com/legrch/farol/modules/computer/app/ports/client"
	connector "github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/modules/computer/domain/settings"
)

// Stopper is who asks for a Stop.
type Stopper string

const (
	// Owner: the owner's own Stop. The connection is not owed back.
	Owner Stopper = "owner"
	// Quit: the saved connection stays as it is, for the next launch.
	Quit Stopper = "quit"
	// Update: an installed update takes the place of the app. The connection is
	// owed back, by the next launch or where the update is called off.
	Update Stopper = "update"
)

// StopCommand stops the connector. The end of its context bounds the waiting for
// a start under way and for the members, never the halt.
type StopCommand struct{ By Stopper }

// StopResult is its answer: done only where the stop is confirmed and what By
// asks to be saved is saved. Drain names an update's drain to CalledOff.
type StopResult struct {
	Outcome
	Drain string
}

// Stop takes a Stop at once: nothing is started after it began, by the owner or
// by Farol, until it ends.
func (s *Service) Stop(ctx context.Context, command StopCommand) (*StopResult, error) {
	kept := context.WithoutCancel(ctx)
	// It outlasts the record: until then the settings name a connector that a
	// check could still be claimed for.
	defer s.deps.Slot.Stop()()
	// What a start of Farol's own left to settle, this Stop speaks for.
	s.deps.Starts.Waited()
	s.mu.lock()
	s.stopping++
	s.withdraw()
	// This Stop speaks for itself, whatever an earlier answer still owed; only
	// what the owner's Stop is owed stays his under an update's and Quit's.
	owners := command.By == Owner || s.owed != nil && s.owed.owner
	s.owed = nil
	s.mu.unlock()
	s.move()
	// The owner's Disconnect is marked before anything ends: until the settings
	// say it, nothing of Farol's own connects, whatever becomes of this core.
	// Ending a connector is never held back by the mark.
	release := func(context.Context) {}
	if command.By == Owner {
		release = s.deps.Starts.HoldResume(kept)
	}
	defer func() {
		s.mu.lock()
		s.stopping--
		s.mu.unlock()
		s.move()
	}()
	// What its waiting came to does not hold the Stop back: the start under way
	// is cancelled, and the halt waits for it again within its own bound.
	if command.By == Quit {
		_ = s.deps.Resume.Close(ctx)
		s.deps.Starts.Signal(kept, capability.ConnectionClosed)
	} else {
		_ = s.deps.Resume.Stop(ctx)
		defer s.deps.Resume.Stopped()
		s.deps.Starts.Signal(kept, capability.ConnectionStopping)
	}
	taken := capability.ConnectionDrain{WasRunning: s.deps.Starts.State().Running, Before: s.deps.Records.Current(kept)}
	halted := s.deps.Starts.Stop(ctx, capability.ConnectionStop{Owner: command.By == Owner, Update: command.By == Update})
	result := &StopResult{Outcome: answered(halted)}
	if command.By != Quit {
		s.mu.lock()
		switch {
		case halted.Code == client.TunnelEarlierClient, halted.Status != Done && command.By == Update && owners:
			s.owe(owners, halted.Begun)
		case halted.Status == Done:
			// A confirmed halt asked the lock: a client waited for before is gone.
			s.earlierClosed = s.waited
		}
		s.mu.unlock()
	}
	// Quit records only the owner's Stop that was still owed: its own halt has
	// now found the client gone.
	if halted.Status != Done || command.By == Quit && !owners {
		return result, nil
	}
	purpose := connector.StopRequested
	if !owners {
		purpose = connector.StopForUpdate
	}
	// The Stop is confirmed: a record that fails is no refusal any more.
	var recorded capability.Recorded
	if s.clientEnded(kept) {
		recorded = s.deps.Records.Settled(kept)
	} else {
		recorded = s.deps.Records.Stopped(kept, connector.Stop{Purpose: purpose}, s.deps.Now())
	}
	if recorded.Status != Done {
		code := connector.RefusedStopUnconfirmed
		// An unknown outcome that no end of a client settles outlives the Stop.
		// This one ended what runs and settled the Stops before it, and says
		// what stays unknown.
		if recorded.Code == string(connector.RefusedUnknown) {
			code = connector.RefusedUnknown
		}
		result.Outcome = Outcome{Status: Unknown, Code: string(code)}
		return result, nil
	}
	// Saved: the settings say what the owner took back.
	release(kept)
	if command.By == Update {
		taken.Stopped = recorded.Document
		result.Drain = s.keep(taken)
	}
	if owners && s.deps.Receipts.Clear(kept) != nil {
		result.Outcome = Outcome{Status: Unknown, Code: codeReceipt}
	}
	return result, nil
}

// clientEnded reports a saved runtime of unknown outcome whose tunnel client the
// confirmed halt has ended: no client runs, and the start owner holds no effect
// without a known end. A confirmed halt alone does not say the second.
func (s *Service) clientEnded(ctx context.Context) bool {
	current := s.deps.Records.Current(ctx)
	return current != nil && settings.Unsettled(current) && !s.deps.Starts.State().Unresolved
}

// keep remembers the newest update's drain.
func (s *Service) keep(taken capability.ConnectionDrain) string {
	name := s.deps.NewID()
	s.mu.lock()
	defer s.mu.unlock()
	s.drain, s.drained = &taken, name
	return name
}
