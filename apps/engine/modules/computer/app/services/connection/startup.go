package connection

import "context"

const (
	keyAdmission     Step = "credential-admission"
	keySaved         Step = "credentials"
	connectAdmission Step = "connection-admission"
	connecting       Step = "connection"
	connected        Step = "complete"
)

// begun is one start of the owner. ctx ends with every Stop, and word, that it is
// his last one, with a Stop of his own alone.
type begun struct {
	ctx, word          context.Context
	cancel, contradict context.CancelFunc
	// ownerStops is captured under the same lock as registration. Every
	// Disconnect after this point withdraws ctx.
	ownerStops uint64
	// Only the newest window Stop registered before removal can settle this start.
	stop *verdict
}

// begin registers one start of the owner, which a Stop then finds. Of those that
// save and connect there is one at a time.
func (s *Service) begin(ctx context.Context, connects bool) (*begun, func(), bool) {
	s.mu.lock()
	defer s.mu.unlock()
	if s.closed || s.stopping > 0 || connects && s.connecting {
		return nil, nil, false
	}
	mine := &begun{ownerStops: s.ownerStops}
	mine.word, mine.contradict = context.WithCancel(ctx)
	mine.ctx, mine.cancel = context.WithCancel(mine.word)
	s.starts[mine] = struct{}{}
	s.connecting = s.connecting || connects
	return mine, func() {
		s.mu.lock()
		delete(s.starts, mine)
		s.connecting = s.connecting && !connects
		s.mu.unlock()
		mine.contradict()
	}, true
}

// withdraw ends every start of the owner under way. After a Stop of his own none
// of them is his last word any more. The caller holds mu.
func (s *Service) withdraw(owners bool) { s.withdrawExcept(owners, nil) }
func (s *Service) withdrawExcept(owners bool, keep *begun) {
	for start := range s.starts {
		if start == keep {
			continue
		}
		start.cancel()
		if owners {
			start.contradict()
		}
	}
}
