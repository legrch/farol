package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// measurement is what is held of it, read and written under mu.
type measurement struct {
	enabled bool
	// served is what the last acknowledged publication carried of held.
	held   *settings.Controls
	served *settings.Controls
	// owed says that something needs one also where none is published.
	owed func() bool
}

// owe installs the journal check for an unfinished task. The first chosen
// Codex that needs the answer asks once, even without a publication.
func owe(s *Capability, unfinished func() bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.measured.owed = once(unfinished)
}

// once asks at the first call, and answers every other with what that was told.
func once(ask func() bool) func() bool {
	asking, asked, answer := gate.New(), false, false
	return func() bool {
		asking.Lock()
		defer asking.Unlock()
		if !asked {
			asked, answer = true, ask()
		}
		return answer
	}
}

func (s *Capability) proven() *settings.Controls {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.measured.held
}

// unproven names the Codex the document chose for its tasks, where a measurement of
// it is wanted and none is held.
func (s *Capability) unproven(saved *document.Object) *settings.Codex {
	chosen := settings.Unmeasured(saved, s.proven())
	if chosen == nil || !s.wanted() {
		return nil
	}
	return chosen
}

// wanted reports that something would use a measurement: a launch that may control
// tasks publishes it, and one that may not still has the owner's stop of an
// unfinished handoff task, its only reader there. What is owed is asked outside mu:
// it reads a disk.
func (s *Capability) wanted() bool {
	s.mu.Lock()
	enabled, owed := s.measured.enabled, s.measured.owed
	s.mu.Unlock()
	return enabled || owed != nil && owed()
}

// beside states what a check proved of the further controls, for
// Writer.Beside: it is held from the turn of that change, so that its
// publication carries it.
func (s *Capability) beside(controls *settings.Controls) func() (undo func()) {
	return func() func() { return s.remember(controls) }
}

// remember holds one measurement in the place of the last.
func (s *Capability) remember(next *settings.Controls) (undo func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	previous := s.measured.held
	s.measured.held = next
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		// A later change's measurement is its own to take back.
		if s.measured.held == next {
			s.measured.held = previous
		}
	}
}

// recheck takes the measurement of a check nobody asked for, only of the file the
// saved document chose and only where none of it is held: one an owner's check took
// meanwhile stands. The caller holds the turn.
func (s *Capability) recheck(saved *document.Object, found settings.Checked) bool {
	if s.unproven(saved) == nil || !settings.Rechecks(saved, found) {
		return false
	}
	s.remember(&found.Controls)
	return true
}

// behind reports that the last publication carried other facts than are held.
func (s *Capability) behind() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.measured.enabled && !s.measured.held.Same(s.measured.served)
}

// offered is what a publication made now carries.
func (s *Capability) offered() *settings.Controls {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.measured.enabled {
		return nil
	}
	return s.measured.held
}

// carried counts what an acknowledged publication carries.
func (s *Capability) carried(controls *settings.Controls) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.measured.served = controls
}

// publishing asks for the publication of saved with what is held beside it. That
// counts as carried only once a publication is acknowledged. The caller holds the
// turn.
func (s *Capability) publishing(ctx context.Context, publisher peerport.DocumentPublisher, saved *document.Object) error {
	controls := s.offered()
	acknowledged, err := publisher.Publish(ctx, peerport.PublishParams{
		Saved:    saved,
		Measured: controls,
	})
	if err == nil && acknowledged {
		s.carried(controls)
		s.signalClaude()
	}
	return err
}

// amending tells the publication in force what is held, which is asked of it alone:
// nothing is withdrawn for it. The caller holds the turn.
func (s *Capability) amending(ctx context.Context) error {
	controls := s.offered()
	amended, err := s.authority.Amend(ctx, peerport.AmendParams{
		Saved:    s.floored(s.current()),
		Measured: controls,
	})
	if err == nil && amended {
		s.carried(controls)
		s.signalClaude()
	}
	return err
}
