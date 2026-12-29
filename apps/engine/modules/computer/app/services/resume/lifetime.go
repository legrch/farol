package resume

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func (s *Service) serve() {
	defer close(s.ended)
	for {
		s.mu.lock()
		if s.closed {
			queued := s.queue
			s.queue = nil
			s.mu.unlock()
			s.disarm()
			for _, left := range queued {
				left.outcome = Skipped
				close(left.done)
			}
			return
		}
		suspended, stops, slept := s.suspended, s.stops, s.suspensions
		var next *run
		if !suspended && len(s.queue) > 0 {
			next, s.queue = s.queue[0], s.queue[1:]
		}
		s.mu.unlock()
		if next != nil {
			next.outcome = next.work(stops)
			s.intend(stops)
			close(next.done)
			continue
		}
		// A wait that a sleep interrupted begins again in full.
		if suspended || s.armed != slept {
			s.disarm()
		}
		if !suspended && s.due == nil && (s.owed != nil || s.mark != nil && s.mark.pause != nil) {
			s.arm()
		}
		select {
		case <-s.wake:
		case <-s.due:
			s.due, s.stopDue = nil, nil
			s.mu.lock()
			held, stops := s.suspended || s.closed || s.armed != s.suspensions, s.stops
			s.mu.unlock()
			if !held {
				if s.mark != nil {
					s.mark.pause = nil
				}
				s.again(stops)
				s.intend(stops)
			}
		}
	}
}

func (s *Service) arm() {
	s.mu.lock()
	s.armed = s.suspensions
	s.mu.unlock()
	s.due, s.stopDue = s.deps.Timers.Timer(connector.ReverifyDelay)
}

func (s *Service) disarm() {
	if s.stopDue != nil {
		s.stopDue()
	}
	s.due, s.stopDue = nil, nil
}

func (s *Service) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// enqueue takes a turn for work, or answers nil once Close was taken. The
// caller holds mu.
func (s *Service) enqueue(work func(uint64) Outcome) *run {
	if s.closed {
		return nil
	}
	next := &run{work: work, done: make(chan struct{})}
	s.queue = append(s.queue, next)
	s.poke()
	return next
}

// await waits for one turn. Ending ctx ends the waiting, not the run.
func await(ctx context.Context, turn *run) (Outcome, error) {
	if turn == nil {
		return Skipped, nil
	}
	select {
	case <-turn.done:
		return turn.outcome, nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func (s *Service) current() *document.Object { return s.deps.Records.Current(s.ctx) }

// succeeded reports a command that did what it was asked.
func succeeded(answer capability.ResumeAnswer) bool {
	return answer.Status == connector.RecordDone && answer.Code == ""
}

// intend publishes, after a turn, whether Farol still means to give the saved
// connection back: it holds a refused start to ask again, or the check of a file
// mark keeps one back. On the service's goroutine.
func (s *Service) intend(stops uint64) {
	switch {
	case s.owed != nil:
		s.restores(true, s.owedStops)
	default:
		s.restores(s.marking(), stops)
	}
}

// restores sets what View answers. The watch of the connection looks by itself,
// so nobody is told.
func (s *Service) restores(restoring bool, stops uint64) {
	s.mu.lock()
	defer s.mu.unlock()
	s.givingBack, s.givingBackStops = restoring, stops
}

// intends reports that Farol itself still means to give the saved connection
// back. The caller holds mu.
func (s *Service) intends() bool {
	return s.givingBack && s.givingBackStops == s.stops && s.stopping == 0 && !s.unsaved && !s.closed
}
