package connection

import (
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
)

// supervisionPeriod is the time between two checks of a running transport.
const supervisionPeriod = 30 * time.Second

// maxReports is how many recoveries are kept for the window.
const maxReports = 8

// supervise checks the transport on its timer until Close, and asks there about
// an earlier client that a Stop is owed over.
func (s *Capability) supervise() {
	defer s.leave()
	times, stop := s.deps.Timers.Ticker(supervisionPeriod)
	defer stop()
	for {
		select {
		case <-times:
			if !s.followUp() {
				s.check()
			}
			s.takeWaited()
			s.askAgain()
		case <-s.ctx.Done():
			return
		}
	}
}

// failed has a transport that the owner's own check found failed looked at as
// soon as that can find anything.
func (s *Capability) failed() {
	s.mu.Lock()
	s.due = true
	s.mu.Unlock()
	s.followUp()
}

// followUp begins the check that is owed, and says whether it did. A command that
// checks holds the slot until its end and is served until its answer, and a look
// finds nothing meanwhile: the check stays owed until the word that a command was
// answered, or the timer where that word is lost.
func (s *Capability) followUp() bool {
	if s.deps.Slot.Busy() || s.deps.Desktop.Facts().Configuring {
		return false
	}
	s.mu.Lock()
	due := s.due
	s.due = false
	s.mu.Unlock()
	if due {
		s.check()
	}
	return due
}

// check begins one check in the background. Beside one under way a second is
// begun, which its owner runs where the first is out of date; more add nothing.
func (s *Capability) check() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.checks > 1 {
		return
	}
	s.checks++
	s.jobs++
	go func() {
		defer s.leave()
		reports := s.deps.Starts.Observe(s.ctx)
		s.takeWaited()
		s.mu.Lock()
		s.checks--
		for _, report := range reports {
			s.reported++
			s.reports = append(s.reports, connection.Reported{
				Sequence: s.reported,
				Report:   report,
			})
		}
		s.reports = s.reports[max(len(s.reports)-maxReports, 0):]
		s.mu.Unlock()
		s.move()
	}()
}

// leave ends one goroutine of this owner. The timer leaves only after a close,
// and a check is begun by none after it, so the last to leave is the last.
func (s *Capability) leave() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.jobs--; s.jobs == 0 {
		close(s.ended)
	}
}
