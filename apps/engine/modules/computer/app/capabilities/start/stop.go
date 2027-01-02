package start

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
)

// Stop withdraws what is under way and halts the connector. One asked while
// another runs joins it and answers as it did. No start is admitted until it
// ends. It records nothing of the runtime: that is the caller's to do. The row
// of a Stop the owner joined is the owner's; one that is open already as Farol's
// stays that, and the owner's Stop has a row beside it.
//
// The context carries Quit's deadline, which bounds the waiting for the start
// under way and for the members. It is done only where the stop is confirmed,
// refused only while the journal reads that an original stop restricts, and
// nothing was withdrawn or sent. The owner's Stop is told where no change is
// under way that would finish it. A journal that cannot be read holds no Stop
// back.
func (s *Capability) Stop(ctx context.Context, command capabilityport.ConnectionStop) capabilityport.ConnectionStopped {
	kept := context.WithoutCancel(ctx)
	s.mu.Lock()
	// Looked at under the lock which admits a start: none comes between.
	if since := command.Since; since != nil {
		var refusal domain.ConnectorRefusal
		switch {
		case s.running != nil || s.stop != nil:
			refusal = domain.ErrConnectorRunning
		case s.acted > *since:
			refusal = domain.ErrConnectorAuthority
		}
		if refusal != "" {
			s.mu.Unlock()
			return capabilityport.ConnectionStopped{ConnectionAnswer: refused(refusal)}
		}
	}
	if other := s.stop; other != nil {
		joins := stopSource(command) == logOwner && other.source != logOwner
		beside := joins && other.told
		if joins {
			other.source = logOwner
		}
		s.mu.Unlock()
		end := haltUnconfirmed
		if beside {
			told := s.beginRow(kept, connectorOperation{
				kind:   logStop,
				source: logOwner,
			})
			defer func() { told(kept, stopEnd(end)) }()
		}
		select {
		case <-other.done:
			switch {
			case other.result.Status == connector.RecordDone:
				end = haltConfirmed
			case other.result.Code == clientport.TunnelEarlierClient:
				end = haltHeld
				// The one that ran may not be the owner's, and his Stop saves the
				// unknown runtime whichever of them halts.
				if command.Owner && !other.result.Left {
					s.doubt(kept)
				}
			}
			return other.result
		case <-ctx.Done():
			return capabilityport.ConnectionStopped{ConnectionAnswer: answer(connector.RecordUnknown, string(domain.ErrConnectorStopUnconfirmed))}
		}
	}
	mine := &stopping{
		done:     make(chan struct{}),
		source:   stopSource(command),
		finishes: command.Since != nil,
	}
	s.stop = mine
	begun := s.begun
	s.mu.Unlock()
	mine.result.ConnectionAnswer = answer(connector.RecordUnknown, string(domain.ErrConnectorStopUnconfirmed))
	defer func() {
		s.mu.Lock()
		s.stop = nil
		s.mu.Unlock()
		close(mine.done)
	}()
	mine.result = s.stopNow(ctx, command, mine)
	mine.result.Begun = begun
	return mine.result
}

// stopSource is who the operations log says asked for it.
func stopSource(c capabilityport.ConnectionStop) string {
	if c.Owner && !c.Renewed && !c.Change && c.Since == nil {
		return logOwner
	}
	return logFarol
}

// stopEnded is why a Stop closes the session.
func stopEnded(c capabilityport.ConnectionStop) connector.SessionEnd {
	switch {
	case c.Change:
		return connector.EndedByChange
	case c.Owner:
		return connector.EndedByOwner
	}
	return connector.EndedByQuit
}

// stopping is the ordinary Stop under way. result is read once done is closed.
type stopping struct {
	done   chan struct{}
	result capabilityport.ConnectionStopped
	// source is whose the row is and told says that it is open, both under the
	// owner's mu.
	source string
	told   bool
	// finishes says that it finishes the answer of an earlier one.
	finishes bool
}

func (s *Capability) stopNow(until context.Context, command capabilityport.ConnectionStop, mine *stopping) capabilityport.ConnectionStopped {
	kept := context.WithoutCancel(until)
	// Looked at before anything: a refused Stop withdraws nothing.
	if code := s.barred(kept, command.Owner); code != "" {
		return capabilityport.ConnectionStopped{ConnectionAnswer: refused(code)}
	}
	s.mu.Lock()
	s.gaveUp = false
	s.mu.Unlock()
	// A check that lasts between its calls locks no Stop out, and none goes on
	// over a connector that was stopped.
	s.deps.Slot.EndChecks()
	// Asked before the withdrawal: what it ends at once was still under way.
	under := s.starting()
	// The cancellation precedes the wait for the turn, so that a repair which
	// has it opens nothing afterwards.
	s.withdraw()
	if s.take(until) {
		defer s.turn.Unlock()
		asked := order{
			ordinary: mine,
			under:    under,
			ended:    stopEnded(command),
		}
		switch _, end := s.ordered(until, asked, new(connector.StartRevision)); end {
		case haltConfirmed:
			return capabilityport.ConnectionStopped{ConnectionAnswer: answer(connector.RecordDone, "")}
		case haltLeft:
			return capabilityport.ConnectionStopped{
				ConnectionAnswer: answer(connector.RecordUnknown, string(end.unconfirmed())),
				Left:             true,
			}
		case haltHeld:
			if command.Owner {
				s.doubt(kept)
			}
			return capabilityport.ConnectionStopped{ConnectionAnswer: answer(connector.RecordUnknown, string(end.unconfirmed()))}
		case haltUntouched:
			// A start under way was withdrawn: something did happen.
			if !under {
				return capabilityport.ConnectionStopped{ConnectionAnswer: refused(domain.ErrConnectorStopUnconfirmed)}
			}
		}
	}
	return capabilityport.ConnectionStopped{ConnectionAnswer: answer(connector.RecordUnknown, string(domain.ErrConnectorStopUnconfirmed))}
}

// barred is why an original stop refuses this Stop, empty where none does.
func (s *Capability) barred(ctx context.Context, owner bool) domain.ConnectorRefusal {
	if !s.restricting(ctx) {
		return ""
	}
	if !owner || s.deps.Reservation.Held(ctx) {
		return domain.ErrConnectorStopUnconfirmed
	}
	// No change is under way now. One may have ended between the two looks, so
	// the journal is read again.
	if s.restricting(ctx) {
		return codeStopUnfinished
	}
	return ""
}

// doubt saves a runtime that still reads as running as one of unknown outcome,
// after a halt that only an earlier client keeps from being confirmed. Nothing
// gives such a runtime back, and a Stop that finds the client gone settles it.
// A write that fails leaves it as it was.
func (s *Capability) doubt(ctx context.Context) {
	held, _, shown := s.held(ctx)
	runtime := held.Connector.Runtime
	if !shown || runtime == nil || runtime.State == connector.RuntimeUnknown {
		return
	}
	s.deps.Records.Record(ctx, request.Runtime(connector.RuntimeObservation{
		State:              connector.RuntimeUnknown,
		RuntimeGeneration:  runtime.RuntimeGeneration,
		ComputerGeneration: held.Computer.Generation,
		BuildID:            s.deps.BuildID,
	}, s.deps.Now()))
}
