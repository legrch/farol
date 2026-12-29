package connection

import (
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func refused(code connector.Refusal) Outcome { return Outcome{Status: Refused, Code: string(code)} }

func answered(answer capability.ConnectionAnswer) Outcome {
	return Outcome{Status: answer.Status, Code: answer.Code, RetryAt: answer.RetryAt, Attempt: answer.Attempt, Evidence: answer.Evidence,
		Gone: answer.Gone}
}

// leave ends one goroutine of this service. The timer leaves only after a close,
// and a check is begun by none after it, so the last to leave is the last.
func (s *Service) leave() {
	s.mu.lock()
	defer s.mu.unlock()
	if s.jobs--; s.jobs == 0 {
		close(s.ended)
	}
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
func (s *Service) final(mine *begun, out Outcome) Outcome {
	if mine.stop != nil {
		out.Evidence = nil
		if out.Status == Unknown && withdrawn(out.Code) && s.confirmed(mine.stop) {
			return refused(connector.RefusedStart)
		}
	}
	if out.Gone && out.Status == Unknown {
		out.Status = Refused
	}
	out.StopSettles = out.Status == Unknown && withdrawn(out.Code) && !s.deps.Starts.State().Unrecorded
	return out
}

func withdrawn(code string) bool {
	switch code {
	case client.TunnelEarlierClient, string(connector.RefusedUnknown), string(connector.RefusedStart):
		return true
	}
	return false
}

func (s *Service) confirmed(stop *verdict) bool {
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
