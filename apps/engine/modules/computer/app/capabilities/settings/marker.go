package settings

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/reduction"
)

// collect takes in the call to the mark that ended since, and reports that none is
// under way. What a late reading found is held as any reading's. The caller holds
// the turn.
func (s *Capability) collect() bool {
	found, read, idle := s.disk.collect()
	if read {
		s.found(found)
	}
	return idle
}

// found holds what the mark was read to say.
func (s *Capability) found(held reduction.HeldAccess) {
	if held.None() {
		return
	}
	for _, taken := range held.Reductions {
		s.asked = s.asked.With(taken, true)
	}
	if held.Unknown {
		s.asked = s.asked.With(reduction.Reduction{}, true)
	}
	s.holdBack()
}

// recall reads the mark before the document is. Until a document is read that
// shows otherwise, all of it is held. Without an answer in time everything is
// held, by this engine alone: the mark still says what it says.
func (s *Capability) recall() {
	found, read, idle := s.disk.recall()
	if read {
		s.found(found)
	}
	if !idle {
		s.withhold(false)
	}
}

// record brings the mark to what is held now, and writes nothing where it holds
// it already. A failure is tried again: by the next change, and beside the
// window's asking.
func (s *Capability) record() {
	s.bring(func() reduction.HeldAccess { return s.asked.Marked(s.announced) })
}

// bring has the mark hold exactly what is answered once an earlier call is taken
// in: a reading that ends late adds to what is held, and may not be written over
// by what was held before it. Where that call is still under way nothing is
// written and nobody waits: the next one writes what holds then.
func (s *Capability) bring(holds func() reduction.HeldAccess) {
	if !s.disk.recalled {
		return
	}
	s.collect()
	s.disk.record(holds())
	s.mu.Lock()
	defer s.mu.Unlock()
	s.unmarked = !s.disk.recorded
	if s.unmarked {
		s.remark = s.deps.Now().Add(roomRetry)
	}
}

// unmark ends the mark for the owner's word that the saved settings stand, and
// reports that the next start finds nothing held. What was asked stays held here
// until that word is saved.
func (s *Capability) unmark() bool {
	s.announced = nil
	s.bring(func() reduction.HeldAccess { return reduction.Holds{}.Marked(s.announced) })
	return s.disk.recorded
}
