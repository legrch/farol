package start

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/verdict"
)

// A start or a repair that is its own command has one row of the operations log,
// ended once. A start which was withdrawn after its client was sent cannot say
// what became of it: the halt which closes what it sent can. Its row is left to
// that halt. The start does not wait for it, since that halt waits for the start.

// What the operations log says was asked of the connector.
const (
	logStart  = "connection.start"
	logRepair = "connection.repair"
	logStop   = "connection.stop"
	logHealth = "connection.health"
)

// Who the operations log says asked: the owner, or Farol by itself.
const (
	logOwner = "You"
	logFarol = "Setup"
)

// connectorOperation is one row's subject.
type connectorOperation struct {
	kind   string
	source string
}

// connectorEnd is what became of an operation as its row says it. The zero
// value is one that did what was asked.
type connectorEnd struct {
	// code is the answer's own; empty where it did what was asked.
	code string
	// lost: the end of what was sent is not known, whatever code alone says.
	lost bool
}

// The samples of the running connector's health.
const (
	sampleHealthy = "healthy"
	sampleFailed  = "failed"
	sampleUnknown = "unknown"
)

// connectorSample is one passive health check of a running connector.
type connectorSample struct {
	// runtime names the connector that was sampled.
	runtime string
	// state is one of the samples; a check that took none is not told.
	state string
	took  time.Duration
}

// healthTold is the health of the running connector as the operations log was last
// told it, and of which connector.
type healthTold struct {
	// gate guards the rest. It is not the log's: a row is written while it is held.
	gate    gate.Lock
	runtime string
	health  string
}

// beginRow writes the pending row of an operation and answers what writes the
// observed one, once. A row that cannot be written is left out; the log counts
// it and nothing else happens. The log waits for a row only shortly, so a disk
// that does not answer holds back no start and no stop.
func (s *Capability) beginRow(ctx context.Context, operation connectorOperation) func(context.Context, connectorEnd) {
	id, begun := s.deps.RowIDs.NewID(), s.deps.Now()
	s.deps.Log.Write(ctx, audit.Own{
		Source:  operation.source,
		Kind:    operation.kind,
		Outcome: verdict.OutcomePending,
		Lifecycle: &audit.Lifecycle{
			ID:    id,
			Phase: "started",
		},
	})
	// Filled by the first end told; there is no second.
	ended := make(chan struct{}, 1)
	return func(ctx context.Context, end connectorEnd) {
		select {
		case ended <- struct{}{}:
			outcome, code := verdict.Settled(end.code, end.lost)
			s.deps.Log.Write(ctx, audit.Own{
				Source:  operation.source,
				Kind:    operation.kind,
				Outcome: outcome,
				Code:    code,
				Took:    s.deps.Now().Sub(begun),
				Lifecycle: &audit.Lifecycle{
					ID:    id,
					Phase: "observed",
				},
			})
		default:
		}
	}
}

// sampled writes a row where the health of this connector changed. Every
// connector begins as healthy.
func (s *Capability) sampled(ctx context.Context, sample connectorSample) {
	var code string
	switch sample.state {
	case sampleHealthy:
	case sampleFailed:
		code = "CONNECTION_HEALTH_FAILED"
	case sampleUnknown:
		code = "OPERATION_OUTCOME_UNKNOWN"
	default:
		return
	}
	s.last.gate.Lock()
	defer s.last.gate.Unlock()
	if s.last.runtime != sample.runtime || s.last.health == "" {
		s.last.runtime, s.last.health = sample.runtime, sampleHealthy
	}
	if s.last.health == sample.state {
		return
	}
	s.last.health = sample.state
	outcome, recorded := verdict.Settled(code, false)
	s.deps.Log.Write(ctx, audit.Own{
		Source:  logFarol,
		Kind:    logHealth,
		Outcome: outcome,
		Code:    recorded,
		Took:    sample.took,
	})
}

// row opens the row of a start or a repair and answers what writes its end, or
// leaves it to a halt where left says so. A start under a key change is part of its
// caller's change, which has a row of its own.
func (s *Capability) row(ctx context.Context, intent connector.StartIntent) func(outcome capabilityport.ConnectionAnswer, left bool) capabilityport.ConnectionAnswer {
	if intent.Reserved() {
		return func(outcome capabilityport.ConnectionAnswer, _ bool) capabilityport.ConnectionAnswer { return outcome }
	}
	operation := connectorOperation{
		kind:   logStart,
		source: logOwner,
	}
	if intent.Repairs() {
		operation.kind = logRepair
	}
	if intent.ByFarol() {
		operation.source = logFarol
	}
	kept := context.WithoutCancel(ctx)
	ended := s.beginRow(kept, operation)
	return func(outcome capabilityport.ConnectionAnswer, left bool) capabilityport.ConnectionAnswer {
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
func startEnd(outcome capabilityport.ConnectionAnswer) connectorEnd {
	end := connectorEnd{
		code: outcome.Code,
		lost: outcome.Attempt != nil && outcome.Attempt.Unknown,
	}
	if outcome.Status != connector.RecordDone && end.code == "" {
		end.code = string(domain.ErrConnectorStart)
	}
	return end
}

// haltedEnd is the end of a row that was left to a halt: a start that failed
// where the halt was confirmed, and one of unknown outcome otherwise.
func haltedEnd(end halting) connectorEnd {
	if end == haltConfirmed {
		return connectorEnd{code: string(domain.ErrConnectorStart)}
	}
	return connectorEnd{
		code: string(domain.ErrConnectorUnknown),
		lost: true,
	}
}

// leaveRow leaves the end of the row of the attempt under way to a halt. One
// which ran since the client was sent decides it at once.
func (s *Capability) leaveRow(told func(halting)) {
	s.mu.Lock()
	var ran halting
	if s.running != nil {
		ran = s.running.halted
	}
	if ran == 0 {
		s.left = append(s.left, told)
	}
	s.mu.Unlock()
	if ran != 0 {
		told(ran)
		return
	}
	s.endLeftOnClose()
}

// sending forgets the halts before the client is sent: none of them closes it.
func (s *Capability) sending() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running != nil {
		s.running.halted = 0
	}
}

// endLeft ends the rows left to a halt as this one came out, and notes it for
// the attempt under way, whose end may come after it.
func (s *Capability) endLeft(end halting) {
	s.mu.Lock()
	left := s.left
	s.left = nil
	if s.running != nil {
		s.running.halted = end
	}
	s.mu.Unlock()
	for _, told := range left {
		told(end)
	}
}

// endLeftOnClose ends as unknown the rows that no halt is to come for, once this
// capability is closed. A Quit's Stop closes the supervision before it halts, so the
// first close of a quitting desktop leaves them to that halt.
func (s *Capability) endLeftOnClose() {
	s.mu.Lock()
	nothing := s.closes == 0 || len(s.left) == 0
	s.mu.Unlock()
	if nothing {
		return
	}
	quitting := s.deps.Desktop.Facts().Closed
	s.mu.Lock()
	var left []func(halting)
	if s.closes > 1 || s.closes == 1 && !quitting {
		left, s.left = s.left, nil
	}
	s.mu.Unlock()
	for _, told := range left {
		told(haltUnconfirmed)
	}
}

// haltRow opens the row of a halt that has one of its own and answers what ends it.
func (s *Capability) haltRow(ctx context.Context, asked order) func(halting) {
	source := asked.source
	if stop := asked.ordinary; stop != nil {
		s.mu.Lock()
		source, stop.told = stop.source, true
		s.mu.Unlock()
	}
	if source == "" {
		return func(halting) {}
	}
	ended := s.beginRow(ctx, connectorOperation{
		kind:   logStop,
		source: source,
	})
	return func(end halting) { ended(ctx, stopEnd(end)) }
}
