package admission

import (
	"sync"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Slot is the connector's one task slot. A start, a drain and a change of the
// authority or the key claim it alone. A check or a verification claims it as a
// check: checks do not refuse each other, for one runs inside another, and the
// desktop's own admissions keep two of the owner's apart. While either kind
// holds it the other is refused, and neither waits. The zero value is free.
//
// A check that lasts between its calls holds the slot until its end, which may
// never be told. EndChecks takes it back from every such check, so that none
// locks the owner out. Until the Stop that asked it has ended, none begins.
type Slot struct {
	mu sync.Mutex
	// alone: one claim excludes everything.
	alone bool
	// steps counts the checks that hold it for one call, holds are those that
	// last between calls.
	steps int
	holds map[*lasting]struct{}
	// stops counts the Stops under way. They hold nothing.
	stops int
}

// lasting is one hold that EndChecks ends.
type lasting struct{ ended func() }

var (
	_ capability.StartSlot = (*Slot)(nil)
	_ capability.CheckSlot = (*Slot)(nil)
)

// Claim takes the slot alone, without waiting. Its release frees this claim,
// once.
func (s *Slot) Claim() (release func(), ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy() {
		return nil, false
	}
	s.alone = true
	return s.once(func() { s.alone = false }), true
}

// Check takes the slot for one call of a check, beside other checks and without
// waiting. Its release ends this call's claim, once.
func (s *Slot) Check() (release func(), ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.alone {
		return nil, false
	}
	s.steps++
	return s.once(func() { s.steps-- }), true
}

// Send takes the slot as Check does, for a call that may lead to a Send. A Stop
// under way refuses it.
func (s *Slot) Send() (release func(), ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.alone || s.stops > 0 {
		return nil, false
	}
	s.steps++
	return s.once(func() { s.steps-- }), true
}

// Hold takes the slot as Send does, for a check that lasts between its calls.
// ended is called where EndChecks ended the hold, after which its release does
// nothing.
func (s *Slot) Hold(ended func()) (release func(), ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.alone || s.stops > 0 {
		return nil, false
	}
	if s.holds == nil {
		s.holds = map[*lasting]struct{}{}
	}
	hold := &lasting{ended: ended}
	s.holds[hold] = struct{}{}
	return s.once(func() { delete(s.holds, hold) }), true
}

// Stop lets no check begin that could send, until its release, once. It holds
// nothing: what has the slot goes on, and EndChecks ends the checks.
func (s *Slot) Stop() (release func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stops++
	return s.once(func() { s.stops-- })
}

// EndChecks ends every hold that lasts between calls and tells each. A call of
// a check that runs now keeps its claim: it ends by itself.
func (s *Slot) EndChecks() {
	s.mu.Lock()
	ended := s.holds
	s.holds = nil
	s.mu.Unlock()
	for hold := range ended {
		hold.ended()
	}
}

// Busy reports that somebody holds the slot now.
func (s *Slot) Busy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.busy()
}

// Claimed reports that the slot is claimed alone now.
func (s *Slot) Claimed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.alone
}

// busy is asked with mu held.
func (s *Slot) busy() bool { return s.alone || s.steps > 0 || len(s.holds) > 0 }

// once is a release under mu that acts the first time alone.
func (s *Slot) once(free func()) func() {
	return sync.OnceFunc(func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		free()
	})
}
