package connection

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
)

// maxAsks bounds how often Farol looks, once a supervision period, whether an
// earlier client closed.
const maxAsks = 20

// debt is the Stop Farol still owes after an answer that only waited for an
// earlier client to close.
type debt struct {
	// owner says that it finishes the owner's Stop and records it.
	owner bool
	// since is the Begun of that answer: once a start begun after it sent or
	// wrote something, nothing is owed any more.
	since uint64
	asked int
}

// A later stop preserves the owner's answer. The caller holds mu.
func (s *Capability) owe(owner bool, begun uint64) {
	owner = owner || s.owed != nil && s.owed.owner
	s.owed, s.waited, s.earlierClosed = &debt{
		owner: owner,
		since: begun,
	}, true, false
}

// cancelOwed drops the debt: a command of the owner speaks for itself, also
// for what a start of Farol's own left before it.
func (s *Capability) cancelOwed() {
	s.deps.Starts.Waited()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.owed = nil
}

// started takes up the answer of a start that only waited for an earlier client:
// its runtime is saved as unknown, which the Stop settles. A Stop that runs
// beside it, or ran, decides for itself, and once done says that it closed.
func (s *Capability) started(answer capabilityport.ConnectionAnswer) {
	if answer.Code != clientport.TunnelEarlierClient {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.waited, s.earlierClosed = true, false
	if s.stopping == 0 && s.owed == nil {
		s.owe(false, answer.Begun)
	}
}

// takeWaited takes up a start of Farol's own that only waited, at the launch, in
// a later run of the resume or in a recovery: its answer comes to nobody here.
func (s *Capability) takeWaited() {
	if begun := s.deps.Starts.Waited(); begun != 0 {
		s.started(capabilityport.ConnectionAnswer{
			Code:  clientport.TunnelEarlierClient,
			Begun: begun,
		})
	}
}

// earlier is what the window says. The caller holds mu.
func (s *Capability) earlier() connector.EarlierClient {
	switch {
	case s.owed != nil && s.owed.asked < maxAsks:
		return connector.EarlierClosing
	case s.owed != nil:
		return connector.EarlierOpen
	case s.earlierClosed:
		return connector.EarlierClosed
	}
	return ""
}

// askAgain asks whether the earlier client still holds its lock and, once it
// does not, runs the one Stop that is owed. It starts nothing.
func (s *Capability) askAgain() {
	s.mu.Lock()
	owed := s.owed
	due := owed != nil && owed.asked < maxAsks && !s.closed && s.stopping == 0 && len(s.starts) == 0
	s.mu.Unlock()
	if !due || s.deps.Desktop.Facts().Closed {
		return
	}
	if s.deps.Earlier.Earlier() {
		s.asked(owed)
		return
	}
	// As during the owner's own Stop: no check and no start of the owner goes
	// beside it and its record.
	defer s.deps.Slot.Stop()()
	s.mu.Lock()
	if s.owed != owed || s.stopping > 0 || len(s.starts) > 0 {
		s.mu.Unlock()
		return
	}
	s.stopping++
	s.mu.Unlock()
	s.move()
	defer func() {
		s.mu.Lock()
		s.stopping--
		s.mu.Unlock()
		s.move()
	}()
	// As for an ordinary Stop: no run of the resume starts anything until what
	// this one settles is saved.
	_ = s.deps.Resume.Stop(s.ctx)
	var saved connector.StopRecord
	defer func() { s.deps.Resume.Stopped(saved) }()
	// The start owner refuses it where a start did something since the answer.
	halted := s.deps.Starts.Stop(s.ctx, capabilityport.ConnectionStop{
		Owner: owed.owner,
		Since: &owed.since,
	})
	switch {
	// An attempt under way may yet do nothing: that is asked about again.
	case halted.Code == clientport.TunnelEarlierClient, halted.Code == string(domain.ErrConnectorRunning):
		s.asked(owed)
	case halted.Status != Done:
		s.paid(owed, false)
	default:
		var closed bool
		saved, closed = s.recordOwed(context.WithoutCancel(s.ctx), owed)
		s.paid(owed, closed)
	}
}

// recordOwed saves what the confirmed Stop settles: the owner's Stop as the
// owner's own, and otherwise the unknown runtime alone. It answers what the
// settings took of the owner's Stop, and whether all that was owed is saved.
func (s *Capability) recordOwed(ctx context.Context, owed *debt) (connector.StopRecord, bool) {
	recorded := connector.Recorded{Status: Done}
	switch {
	case s.clientEnded(ctx):
		recorded = s.deps.Records.Settle(ctx)
	case owed.owner:
		recorded = s.deps.Records.Record(ctx, request.Stopped(connector.Stop{Purpose: connector.StopRequested}, s.deps.Now()))
	}
	switch {
	case !owed.owner:
		return 0, recorded.Status == Done
	case recorded.Status != Done:
		return connector.StopUnsaved, false
	}
	return connector.StopSaved, true
}

// asked counts one question the client outlasted.
func (s *Capability) asked(owed *debt) {
	s.mu.Lock()
	owed.asked++
	last := owed.asked == maxAsks
	s.mu.Unlock()
	if last {
		s.move()
	}
}

// paid ends the debt; closed says that the client ended and what was owed is
// saved.
func (s *Capability) paid(owed *debt, closed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.owed == owed {
		s.owed, s.earlierClosed = nil, closed
	}
}
