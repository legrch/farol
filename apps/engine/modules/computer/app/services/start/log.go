package start

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// A start or a repair that is its own command has one row of the operations log,
// ended once. A start which was withdrawn after its client was sent cannot say
// what became of it: the halt which closes what it sent can. Its row is left to
// that halt. The start does not wait for it, since that halt waits for the start.

// row opens the row of a start or a repair and answers what writes its end, or
// leaves it to a halt where left says so. A start under a key change is part of its
// caller's change, which has a row of its own.
func (s *Service) row(ctx context.Context, intent connector.StartIntent) func(outcome Outcome, left bool) Outcome {
	if intent.Reserved() {
		return func(outcome Outcome, _ bool) Outcome { return outcome }
	}
	operation := capability.ConnectorOperation{Kind: capability.LogStart, Source: capability.LogOwner}
	if intent.Repairs() {
		operation.Kind = capability.LogRepair
	}
	if intent.ByFarol() {
		operation.Source = capability.LogFarol
	}
	kept := context.WithoutCancel(ctx)
	ended := s.deps.Log.Begin(kept, operation)
	return func(outcome Outcome, left bool) Outcome {
		if left {
			s.leaveRow(func(end halting) { ended(kept, haltedEnd(end)) })
		} else {
			ended(kept, startEnd(outcome))
		}
		return outcome
	}
}

// startEnd is a start's end as the operations log says it. What was not done is
// never told without a code: the log reads that as done.
func startEnd(outcome Outcome) capability.ConnectorEnd {
	end := capability.ConnectorEnd{Code: outcome.Code, Lost: outcome.Attempt != nil && outcome.Attempt.Unknown}
	if outcome.Status != connector.RecordDone && end.Code == "" {
		end.Code = string(connector.RefusedStart)
	}
	return end
}

// haltedEnd is the end of a row that was left to a halt: a start that failed
// where the halt was confirmed, and one of unknown outcome otherwise.
func haltedEnd(end halting) capability.ConnectorEnd {
	if end == haltConfirmed {
		return capability.ConnectorEnd{Code: string(connector.RefusedStart)}
	}
	return capability.ConnectorEnd{Code: string(connector.RefusedUnknown), Lost: true}
}

// leaveRow leaves the end of the row of the attempt under way to a halt. One
// which ran since the client was sent decides it at once.
func (s *Service) leaveRow(told func(halting)) {
	s.mu.lock()
	var ran halting
	if s.running != nil {
		ran = s.running.halted
	}
	if ran == 0 {
		s.left = append(s.left, told)
	}
	s.mu.unlock()
	if ran != 0 {
		told(ran)
		return
	}
	s.endLeftOnClose()
}

// sending forgets the halts before the client is sent: none of them closes it.
func (s *Service) sending() {
	s.mu.lock()
	defer s.mu.unlock()
	if s.running != nil {
		s.running.halted = 0
	}
}

// endLeft ends the rows left to a halt as this one came out, and notes it for
// the attempt under way, whose end may come after it.
func (s *Service) endLeft(end halting) {
	s.mu.lock()
	left := s.left
	s.left = nil
	if s.running != nil {
		s.running.halted = end
	}
	s.mu.unlock()
	for _, told := range left {
		told(end)
	}
}

// endLeftOnClose ends as unknown the rows that no halt is to come for, once this
// service is closed. A Quit's Stop closes the supervision before it halts, so the
// first close of a quitting desktop leaves them to that halt.
func (s *Service) endLeftOnClose() {
	s.mu.lock()
	nothing := s.closes == 0 || len(s.left) == 0
	s.mu.unlock()
	if nothing {
		return
	}
	quitting := s.deps.Desktop.Closed()
	s.mu.lock()
	var left []func(halting)
	if s.closes > 1 || s.closes == 1 && !quitting {
		left, s.left = s.left, nil
	}
	s.mu.unlock()
	for _, told := range left {
		told(haltUnconfirmed)
	}
}

// haltRow opens the row of a halt that has one of its own and answers what ends it.
func (s *Service) haltRow(ctx context.Context, asked order) func(halting) {
	source := asked.source
	if stop := asked.ordinary; stop != nil {
		s.mu.lock()
		source, stop.told = stop.source, true
		s.mu.unlock()
	}
	if source == "" {
		return func(halting) {}
	}
	told := s.deps.Log.Begin(ctx, capability.ConnectorOperation{Kind: capability.LogStop, Source: source})
	return func(end halting) { told(ctx, stopEnd(end)) }
}
