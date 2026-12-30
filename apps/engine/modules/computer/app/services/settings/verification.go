package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// measurement is what is held of it, read and written under mu.
type measurement struct {
	enabled bool
	// served is what the last acknowledged publication carried of held.
	held, served *settings.Controls
	// owed says that something needs one also where none is published.
	owed func() bool
}

// Owe installs the journal check for an unfinished task. The first chosen
// Codex that needs the answer asks once, even without a publication.
func Owe(s *Service, unfinished func() bool) {
	s.mu.lock()
	defer s.mu.unlock()
	s.measured.owed = once(unfinished)
}

// once asks at the first call, and answers every other with what that was told.
func once(ask func() bool) func() bool {
	asking, asked, answer := make(gate, 1), false, false
	return func() bool {
		asking.lock()
		defer asking.unlock()
		if !asked {
			asked, answer = true, ask()
		}
		return answer
	}
}

func (s *Service) proven() *settings.Controls {
	s.mu.lock()
	defer s.mu.unlock()
	return s.measured.held
}

// unproven names the Codex the document chose for its tasks, where a measurement of
// it is wanted and none is held.
func (s *Service) unproven(saved *document.Object) *settings.Codex {
	chosen := unmeasured(saved, s.proven())
	if chosen == nil || !s.wanted() {
		return nil
	}
	return chosen
}

// unmeasured is the Codex that saved chose, nil where held is a measurement of it.
func unmeasured(saved *document.Object, held *settings.Controls) *settings.Codex {
	chosen := settings.ChosenCodex(saved)
	if chosen == nil || held != nil && held.ExecutableSHA256 == chosen.ExecutableSHA256 {
		return nil
	}
	return chosen
}

// wanted reports that something would use a measurement: a launch that may control
// tasks publishes it, and one that may not still has the owner's stop of an
// unfinished handoff task, its only reader there. What is owed is asked outside mu:
// it reads a disk.
func (s *Service) wanted() bool {
	s.mu.lock()
	enabled, owed := s.measured.enabled, s.measured.owed
	s.mu.unlock()
	return enabled || owed != nil && owed()
}

// beside states what a check proved of the further controls, for
// Writer.Beside: it is held from the turn of that change, so that its
// publication carries it.
func (s *Service) beside(controls *settings.Controls) func() (undo func()) {
	return func() func() { return s.remember(controls) }
}

// remember holds one measurement in the place of the last.
func (s *Service) remember(next *settings.Controls) (undo func()) {
	s.mu.lock()
	defer s.mu.unlock()
	previous := s.measured.held
	s.measured.held = next
	return func() {
		s.mu.lock()
		defer s.mu.unlock()
		// A later change's measurement is its own to take back.
		if s.measured.held == next {
			s.measured.held = previous
		}
	}
}

// recheck takes the measurement of a check nobody asked for, only of the file the
// saved document chose and only where none of it is held: one an owner's check took
// meanwhile stands. The caller holds the turn.
func (s *Service) recheck(saved *document.Object, found settings.Checked) bool {
	if s.unproven(saved) == nil || !settings.Rechecks(saved, found) {
		return false
	}
	s.remember(&found.Controls)
	return true
}

// behind reports that the last publication carried other facts than are held.
func (s *Service) behind() bool {
	s.mu.lock()
	defer s.mu.unlock()
	return s.measured.enabled && !s.measured.held.Same(s.measured.served)
}

// offered is what a publication made now carries.
func (s *Service) offered() *settings.Controls {
	s.mu.lock()
	defer s.mu.unlock()
	if !s.measured.enabled {
		return nil
	}
	return s.measured.held
}

// carried counts what an acknowledged publication carries.
func (s *Service) carried(controls *settings.Controls) {
	s.mu.lock()
	defer s.mu.unlock()
	s.measured.served = controls
}

// publishing asks for the publication of saved with what is held beside it. That
// counts as carried only once a publication is acknowledged. The caller holds the
// turn.
func (s *Service) publishing(ctx context.Context, publisher peer.DocumentPublisher, saved *document.Object) error {
	controls := s.offered()
	acknowledged, err := publisher.Publish(ctx, saved, controls)
	if err == nil && acknowledged {
		s.carried(controls)
	}
	return err
}

// amending tells the publication in force what is held, which is asked of it alone:
// nothing is withdrawn for it. The caller holds the turn.
func (s *Service) amending(ctx context.Context) error {
	controls := s.offered()
	amended, err := s.authority.Amend(ctx, s.floored(s.current()), controls)
	if err == nil && amended {
		s.carried(controls)
	}
	return err
}
