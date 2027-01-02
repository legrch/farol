// Package slot holds the connector's one task slot, which is never waited for.
package slot

import (
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Capability is the connector's one task slot. A start, a drain and a change of the
// authority or the key claim it alone. A check claims it as a check: checks do
// not refuse each other, for one runs inside another, and the desktop's own
// admissions keep two of the owner's apart. While either kind holds it the other
// is refused, and neither waits. New returns it free.
//
// A check that lasts between its calls holds the slot until its end, which may
// never be told. EndChecks takes it back from every such check, so that none
// locks the owner out. Until the Stop that asked it has ended, none begins.
type Capability struct {
	mu gate.Gate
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
type lasting struct {
	ended func()
}

var (
	_ capabilityport.StartSlot = (*Capability)(nil)
	_ capabilityport.CheckSlot = (*Capability)(nil)
)

// New returns the slot, which nobody holds. Every claim is read and written
// under lock, which is the slot's own.
func New(lock gate.Gate) *Capability {
	return &Capability{mu: lock}
}

// busy is asked with mu held.
func (s *Capability) busy() bool {
	return s.alone || s.steps > 0 || len(s.holds) > 0
}

// once is a release under mu that acts the first time alone.
func (s *Capability) once(free func()) func() {
	released := false
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if released {
			return
		}
		released = true
		free()
	}
}
