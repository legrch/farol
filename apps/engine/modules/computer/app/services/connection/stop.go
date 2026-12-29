package connection

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// StopCommand stops the connector. The end of its context bounds the waiting for
// a start under way and for the members, never the halt.
type StopCommand struct{ By Stopper }

// StopResult is its answer: done only where the stop is confirmed and what By
// asks to be saved is saved. Drain names an update's drain to CalledOff.
type StopResult struct {
	Outcome
	Drain      string
	StopNumber uint64
}

// Stop takes a Stop at once: nothing is started after it began, by the owner or
// by Farol, until it ends.
func (s *Service) Stop(ctx context.Context, command StopCommand) (*StopResult, error) {
	kept := context.WithoutCancel(ctx)
	// Looked at before anything is signalled or withdrawn.
	live := s.live(kept)
	// It outlasts the record: until then the settings name a connector that a
	// check could still be claimed for.
	defer s.deps.Slot.Stop()()
	// What a start of Farol's own left to settle, this Stop speaks for.
	s.deps.Starts.Waited()
	started := s.deps.Now()
	s.mu.lock()
	s.stopping++
	// This Stop speaks for itself, whatever an earlier answer still owed; only
	// what the owner's Stop is owed stays his under an update's and Quit's.
	owners := command.By == Owner || command.By == renewed || s.owed != nil && s.owed.owner
	if owners {
		s.ownerStops++
	}
	stopNumber := s.ownerStops
	s.owed = nil
	var pending *verdict
	if command.By == Owner || command.By == Change || command.By == renewed {
		pending = &verdict{done: make(chan struct{}), until: ctx.Done(), started: started}
		for start := range s.starts {
			start.stop = pending
		}
	}
	s.withdraw(owners)
	s.mu.unlock()
	s.move()
	defer func() {
		s.mu.lock()
		s.stopping--
		if pending != nil {
			close(pending.done)
		}
		s.mu.unlock()
		s.move()
	}()
	// saved is what the settings took of the owner's Stop.
	var saved connector.StopRecord
	if owners {
		saved = connector.StopRefused
	}
	// What its waiting came to does not hold the Stop back: the start under way
	// is cancelled, and the halt waits for it again within its own bound.
	if command.By == Quit {
		_ = s.deps.Resume.Close(ctx)
		s.deps.Starts.Signal(kept, capability.ConnectionClosed)
	} else {
		_ = s.deps.Resume.Stop(ctx)
		defer func() { s.deps.Resume.Stopped(saved) }()
		s.deps.Starts.Signal(kept, capability.ConnectionStopping)
	}
	taken := capability.ConnectionDrain{WasRunning: s.deps.Starts.State().Running, Before: s.deps.Records.Current(kept)}
	halted := s.deps.Starts.Stop(ctx, capability.ConnectionStop{Owner: command.By == Owner || command.By == renewed || command.By == Change,
		Update: command.By == Update, Renewed: command.By == renewed, Change: command.By == Change})
	result := &StopResult{Outcome: answered(halted.ConnectionAnswer), StopNumber: stopNumber}
	if owners && halted.Status != Refused {
		saved = connector.StopUnsaved
	}
	if command.By == Change && halted.Status == Done {
		s.deps.Resume.Ended(live)
	}
	if halted.Left && owners {
		// What an earlier run saved as running is no connector of this one, which
		// runs none, so his wish is recorded although a client of that run may
		// live. The window then offers Connect, and a start waits for that client.
		if s.deps.Records.Stopped(kept, connector.Stop{Purpose: connector.StopRequested}, s.deps.Now()).Status == Done {
			saved = connector.StopSaved
		}
	}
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
	if !owners && command.By != Change {
		purpose = connector.StopForUpdate
	}
	// The Stop is confirmed: a record that fails is no refusal any more.
	var recorded connector.Recorded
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
	if owners {
		saved = connector.StopSaved
	}
	if command.By == Update {
		taken.Stopped = recorded.Document
		result.Drain = s.keep(taken)
		// They end by themselves once the confirmed Stop took their authority.
		if !s.deps.CommandsEnded(ctx, commandsEnd) && s.deps.Desktop.Quitting() {
			// A Quit puts its update off. An update that the owner asked for was
			// held over no command, and nothing keeps him from going back to the
			// earlier version.
			result.Outcome = Outcome{Status: Unknown, Code: string(connector.RefusedStopUnconfirmed)}
		}
	}
	if (owners || command.By == Change) && s.deps.Receipts.Clear(kept) != nil {
		result.Outcome = Outcome{Status: Unknown, Code: codeReceipt}
	}
	if pending != nil {
		pending.confirmed = result.Status == Done && result.Code == "" && !s.deps.Starts.State().Unresolved
	}
	if owners && result.Status == Done && result.Code == "" {
		s.mu.lock()
		s.confirmedStops = max(s.confirmedStops, stopNumber)
		s.mu.unlock()
	}
	return result, nil
}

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
	// Renewed: an owner's Stop whose answer was lost, asked anew by the desktop.
	// It is the owner's in all but who the operations log says asked.
	renewed Stopper = "renewed"
	// Change: the window's folder flow, before it checks the folders. It is no
	// Disconnect: what it ended may be given back.
	Change Stopper = "change"
)

// commandsEnd bounds the wait for the commands that lost their authority with an
// update's Stop, as the members are waited for.
const commandsEnd = 5 * time.Second

// live reports a connector of this engine that nobody stopped: one that runs, one
// whose client died and whose session is still open, and one that a recovery or
// the resume is giving back.
func (s *Service) live(ctx context.Context) bool {
	state := s.deps.Starts.State()
	if state.Running || state.Session.Open || state.Recovering {
		return true
	}
	_, restoring := s.deps.Resume.View(ctx)
	return restoring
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
