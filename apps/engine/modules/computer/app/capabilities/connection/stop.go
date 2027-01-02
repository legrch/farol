package connection

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
)

// StopCommand stops the connector. The end of its context bounds the waiting for
// a start under way and for the members, never the halt.
type StopCommand struct {
	By connection.Stopper
}

// StopResult is its answer: done only where the stop is confirmed and what By
// asks to be saved is saved.
type StopResult struct {
	connection.Outcome
	StopNumber uint64
	revision   uint64
}

// Stop takes a Stop at once: nothing is started after it began, by the owner or
// by Farol, until it ends.
func (s *Capability) Stop(ctx context.Context, cmd StopCommand) *StopResult {
	return s.stop(ctx, cmd, nil, nil)
}

// A replacement ends its own runtime without withdrawing the enclosing Connect.
// Every later Stop still finds that Connect in starts.
func (s *Capability) stop(ctx context.Context, cmd StopCommand, keep *begun, revision *uint64) *StopResult {
	kept := context.WithoutCancel(ctx)
	// Looked at before anything is signalled or withdrawn.
	live := s.live(kept)
	// It outlasts the record: until then the settings name a connector that a
	// check could still be claimed for.
	defer s.deps.Slot.Stop()()
	// What a start of Farol's own left to settle, this Stop speaks for.
	s.deps.Starts.Waited()
	started := s.deps.Now()
	s.mu.Lock()
	s.stopping++
	// This Stop speaks for itself, whatever an earlier answer still owed; only
	// what the owner's Stop is owed stays his under Quit.
	owners := cmd.By == connection.Owner || cmd.By == connection.Renewed || s.owed != nil && s.owed.owner
	if owners {
		s.ownerStops++
	}
	stopNumber := s.ownerStops
	s.owed = nil
	var pending *verdict
	if cmd.By == connection.Owner || cmd.By == connection.Renewed || cmd.By == connection.Change {
		pending = &verdict{
			done:    make(chan struct{}),
			until:   ctx.Done(),
			started: started,
		}
		for start := range s.starts {
			if start != keep {
				start.stop = pending
			}
		}
	}
	s.withdrawExcept(owners, keep)
	s.mu.Unlock()
	s.move()
	defer func() {
		s.mu.Lock()
		s.stopping--
		if pending != nil {
			close(pending.done)
		}
		s.mu.Unlock()
		s.move()
	}()
	// saved is what the settings took of the owner's Stop.
	var saved connector.StopRecord
	if owners {
		saved = connector.StopRefused
	}
	// What its waiting came to does not hold the Stop back: the start under way
	// is cancelled, and the halt waits for it again within its own bound.
	if cmd.By == connection.Quit {
		_ = s.deps.Resume.Close(ctx)
		s.deps.Starts.Signal(kept, capabilityport.ConnectionClosed)
	} else {
		_ = s.deps.Resume.Stop(ctx)
		defer func() { s.deps.Resume.Stopped(saved) }()
		s.deps.Starts.Signal(kept, capabilityport.ConnectionStopping)
	}
	halted := s.deps.Starts.Stop(ctx, capabilityport.ConnectionStop{
		Owner:   cmd.By == connection.Owner || cmd.By == connection.Renewed || cmd.By == connection.Change,
		Renewed: cmd.By == connection.Renewed,
		Change:  cmd.By == connection.Change,
	})
	result := &StopResult{
		Outcome:    answered(halted.ConnectionAnswer),
		StopNumber: stopNumber,
	}
	if owners && halted.Status != Refused {
		saved = connector.StopUnsaved
	}
	if cmd.By == connection.Change && halted.Status == Done {
		s.deps.Resume.Ended(live)
	}
	if halted.Left && owners {
		// What an earlier run saved as running is no connector of this one, which
		// runs none, so his wish is recorded although a client of that run may
		// live. The window then offers Connect, and a start waits for that client.
		if s.deps.Records.Record(kept, request.Stopped(connector.Stop{Purpose: connector.StopRequested}, s.deps.Now())).Status == Done {
			saved = connector.StopSaved
		}
	}
	if cmd.By == connection.Owner || cmd.By == connection.Renewed || cmd.By == connection.Change {
		s.mu.Lock()
		switch {
		case halted.Code == clientport.TunnelEarlierClient:
			s.owe(owners, halted.Begun)
		case halted.Status == Done:
			// A confirmed halt asked the lock: a client waited for before is gone.
			s.earlierClosed = s.waited
		}
		s.mu.Unlock()
	}
	// Quit records only the owner's Stop that was still owed: its own halt has
	// now found the client gone.
	if halted.Status != Done || cmd.By == connection.Quit && !owners {
		return result
	}
	// The Stop is confirmed: a record that fails is no refusal any more.
	var recorded connector.Recorded
	if s.clientEnded(kept) {
		recorded = s.deps.Records.Settle(kept)
	} else {
		recorded = s.deps.Records.Record(kept, request.Stopped(connector.Stop{
			Purpose:  connector.StopRequested,
			Revision: revision,
		}, s.deps.Now()))
	}
	if recorded.Status != Done {
		code := domain.ErrConnectorStopUnconfirmed
		// An unknown outcome that no end of a client settles outlives the Stop.
		// This one ended what runs and settled the Stops before it, and says
		// what stays unknown.
		if recorded.Code == string(domain.ErrConnectorUnknown) {
			code = domain.ErrConnectorUnknown
		}
		result.Outcome = connection.Outcome{
			Status: Unknown,
			Code:   string(code),
		}
		return result
	}
	if recorded.Document != nil {
		result.revision = recorded.Document.Count("revision")
	}
	if owners {
		saved = connector.StopSaved
	}
	if pending != nil {
		pending.confirmed = result.Status == Done && result.Code == "" && !s.deps.Starts.State().Unresolved
	}
	if owners && result.Status == Done && result.Code == "" {
		s.mu.Lock()
		s.confirmedStops = max(s.confirmedStops, stopNumber)
		s.mu.Unlock()
	}
	return result
}

// live reports a connector of this engine that nobody stopped: one that runs, one
// whose client died and whose session is still open, and one that a recovery or
// the resume is giving back.
func (s *Capability) live(ctx context.Context) bool {
	if connection.Live(s.deps.Starts.State()) {
		return true
	}
	_, restoring := s.deps.Resume.View(ctx)
	return restoring
}

// clientEnded reports whether the confirmed halt has ended the client of the
// saved runtime of unknown outcome.
func (s *Capability) clientEnded(ctx context.Context) bool {
	current := s.deps.Records.Current(ctx)
	return connection.ClientEnded(current, s.deps.Starts.State())
}

// A Stop publishes its own result by closing done. A later Stop can finish
// first, so a shared count of confirmations cannot identify the right answer.
type verdict struct {
	done      chan struct{}
	until     <-chan struct{}
	confirmed bool
	started   time.Time
}

// final runs after deregistration and release of the key reservation. The
// lower start owner has already returned, so the halt can finish.
func (s *Capability) final(mine *begun, out connection.Outcome) connection.Outcome {
	if mine.stop != nil {
		out.Evidence = nil
		if out.Status == Unknown && connection.Withdrawn(out.Code) && s.confirmed(mine.stop) {
			return connection.Refused(domain.ErrConnectorStart)
		}
	}
	if out.Gone && out.Status == Unknown {
		out.Status = Refused
	}
	out.StopSettles = out.Status == Unknown && connection.Withdrawn(out.Code) && !s.deps.Starts.State().Unrecorded
	return out
}

func (s *Capability) confirmed(stop *verdict) bool {
	// An ordinary window Stop has no explicit deadline. Cap the wait at
	// the window's owner budget without cancelling the halt itself.
	select {
	case <-stop.done:
		return stop.confirmed
	default:
	}
	left := 5*time.Minute - s.deps.Now().Sub(stop.started)
	if left <= 0 {
		return false
	}
	expired, cancel := s.deps.Timers.Timer(left)
	defer cancel()
	select {
	case <-stop.done:
		return stop.confirmed
	case <-stop.until:
	case <-s.ctx.Done():
	case <-expired:
	}
	// The caller may have released its context after receiving the Stop.
	select {
	case <-stop.done:
		return stop.confirmed
	default:
		return false
	}
}
