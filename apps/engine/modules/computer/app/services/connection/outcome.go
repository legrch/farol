package connection

import (
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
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
