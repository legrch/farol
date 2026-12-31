package dispatch

import (
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

// watch asks again and again until a Stop arrives. A read that was asked and
// failed says nothing about a Stop, so it counts as one. An engine that holds the
// read for too long ends the connection. asked gets a value when the first read
// is out or failed.
func (s *Session) watch(asked chan<- struct{}) {
	defer close(s.watched)
	out := func() {
		select {
		case asked <- struct{}{}:
		default:
		}
	}
	for {
		stopping, err := s.member.Observe(s.ctx, out)
		out()
		switch {
		case s.isClosed():
			return
		case err == nil && !stopping:
		case coded(err, "backpressure"), coded(err, "handler_backpressure"):
			// The read never left this process, or the engine did not take it.
			s.pause(observeAgain)
		default:
			s.close(!s.ended())
			return
		}
	}
}

// coded reports a failure of this code.
func coded(err error, code string) bool {
	var classified *failure.Error
	return errors.As(err, &classified) && classified.Code() == code
}
