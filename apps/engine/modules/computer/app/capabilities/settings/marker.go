package settings

import (
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// The disk under the mark may hang, and what the owner takes away may not wait
// for it. So each call to the mark runs beside its caller, which waits for a
// moment; then the mark counts as not written, or as not known. One call is under
// way at a time: a late end can neither bring an older mark over a newer one nor
// remove a newer one, as the newer one is not written before it.

// markLimit is how long a caller waits for the mark.
const markLimit = 2 * time.Second

// marking is one call to the mark. The call writes into it alone, and closes over
// as it ends; from there on the holder of the turn reads it.
type marking struct {
	// reading says that it asks what the mark holds, and does not change it.
	reading bool
	held    settings.HeldAccess
	err     error
	over    chan struct{}
}

// call runs one call to the mark and reports that it ended within the limit. The
// caller holds the turn, and no other call is under way.
func (s *Capability) call(under *marking, run func(*marking)) bool {
	under.over = make(chan struct{})
	s.marking = under
	expired, stop := s.deps.Timers.Timer(markLimit)
	defer stop()
	go func() {
		defer close(under.over)
		run(under)
	}()
	select {
	case <-under.over:
	case <-expired:
	}
	return s.collect()
}

// collect takes in the call that ended since, and reports that none is under way.
// What a late reading found is held as any reading's. The caller holds the turn.
func (s *Capability) collect() bool {
	if s.marking == nil {
		return true
	}
	select {
	case <-s.marking.over:
	default:
		return false
	}
	ended := s.marking
	s.marking = nil
	s.onDisk, s.recorded = ended.held, ended.err == nil
	if ended.reading {
		s.found()
	}
	return true
}

// found holds what the mark was read to say.
func (s *Capability) found() {
	if s.onDisk.None() {
		return
	}
	for _, taken := range s.onDisk.Reductions {
		s.asked = s.asked.With(taken, true)
	}
	if s.onDisk.Unknown {
		s.asked = s.asked.With(settings.Reduction{}, true)
	}
	s.holdBack()
}

// recall reads the mark before the document is. Until a document is read that
// shows otherwise, all of it is held. Without an answer in time everything is
// held, by this engine alone: the mark still says what it says.
func (s *Capability) recall() {
	if s.recalled {
		return
	}
	s.recalled, s.recorded = true, true
	if s.deps.Held == nil {
		return
	}
	s.recorded = false
	mark := s.deps.Held
	if !s.call(&marking{reading: true}, func(under *marking) { under.held = mark.ReadHeld() }) {
		s.withhold(false)
	}
}

// record brings the mark to what is held now, and writes nothing where it holds
// it already. A failure is tried again: by the next change, and beside the
// window's asking.
func (s *Capability) record() {
	s.bring(func() settings.HeldAccess { return s.asked.Marked(s.announced) })
}

// bring has the mark hold exactly what is answered once an earlier call is taken
// in: a reading that ends late adds to what is held, and may not be written over
// by what was held before it. Where that call is still under way nothing is
// written and nobody waits: the next one writes what holds then.
func (s *Capability) bring(holds func() settings.HeldAccess) {
	if !s.recalled {
		return
	}
	idle := s.collect()
	if held := holds(); !s.recorded || !s.onDisk.Same(held) {
		s.recorded = false
		if mark := s.deps.Held; idle && mark != nil {
			s.call(&marking{held: held}, func(under *marking) {
				if under.held.None() {
					// One that stays where it is says that nothing is held.
					if under.err = mark.DeleteHeld(); under.err == nil {
						return
					}
				}
				under.err = mark.SaveHeld(under.held)
			})
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.unmarked = !s.recorded && s.deps.Held != nil
	if s.unmarked {
		s.remark = s.deps.Now().Add(roomRetry)
	}
}

// unmark ends the mark for the owner's word that the saved settings stand, and
// reports that the next start finds nothing held. What was asked stays held here
// until that word is saved.
func (s *Capability) unmark() bool {
	s.announced = nil
	s.bring(func() settings.HeldAccess { return settings.Holds{}.Marked(s.announced) })
	return s.recorded || s.deps.Held == nil
}
