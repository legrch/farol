package connection

import connectiondomain "github.com/legrch/farol/apps/engine/modules/computer/domain/connection"

const (
	sleep   Event = "sleep"
	wake    Event = "wake"
	network Event = "network"
	// Sample asks for a check now.
	Sample Event = "sample"
)

// supervise checks the transport on its timer until Close, and asks there about
// an earlier client that a Stop is owed over.
func (s *Service) supervise() {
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
func (s *Service) failed() {
	s.mu.lock()
	s.due = true
	s.mu.unlock()
	s.followUp()
}

// followUp begins the check that is owed, and says whether it did. A command that
// checks holds the slot until its end and is served until its answer, and a look
// finds nothing meanwhile: the check stays owed until the word that a command was
// answered, or the timer where that word is lost.
func (s *Service) followUp() bool {
	if s.deps.Busy() || s.deps.Desktop.Facts().Configuring {
		return false
	}
	s.mu.lock()
	due := s.due
	s.due = false
	s.mu.unlock()
	if due {
		s.check()
	}
	return due
}

// check begins one check in the background. Beside one under way a second is
// begun, which its owner runs where the first is out of date; more add nothing.
func (s *Service) check() {
	s.mu.lock()
	defer s.mu.unlock()
	if s.closed || s.checks > 1 {
		return
	}
	s.checks++
	s.jobs++
	go func() {
		defer s.leave()
		reports := s.deps.Starts.Observe(s.ctx)
		s.takeWaited()
		s.mu.lock()
		s.checks--
		for _, report := range reports {
			s.reported++
			s.reports = append(s.reports, connectiondomain.Reported{Sequence: s.reported, Report: report})
		}
		s.reports = s.reports[max(len(s.reports)-maxReports, 0):]
		s.mu.unlock()
		s.move()
	}()
}
