package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/proof"
)

// Measure lets what is measured of the chosen Codex travel beside the saved facts
// where the launch may control tasks. One that may not still has it checked while
// unfinished says that the owner may have to stop a task an earlier one made. An
// absent owner measures nothing.
func (s *Capability) Measure(control bool, unfinished func() bool) {
	if s == nil {
		return
	}
	s.Enable(context.Background(), control)
	owe(s, unfinished)
}

// measurement is what is held of it, read and written under mu. It has no lock of
// its own.
type measurement struct {
	enabled bool
	// served is what the last acknowledged publication carried of held.
	held   *proof.Controls
	served *proof.Controls
	// owed says that something needs one also where none is published.
	owed func() bool
}

// remember holds next in the place of the last one, which it answers.
func (m *measurement) remember(next *proof.Controls) (previous *proof.Controls) {
	previous, m.held = m.held, next
	return previous
}

// undo puts previous back where next is still held.
func (m *measurement) undo(next, previous *proof.Controls) {
	// A later change's measurement is its own to take back.
	if m.held == next {
		m.held = previous
	}
}

// behind reports that the last publication carried other facts than are held.
func (m *measurement) behind() bool {
	return m.enabled && !m.held.Same(m.served)
}

// offered is what a publication made now carries.
func (m *measurement) offered() *proof.Controls {
	if !m.enabled {
		return nil
	}
	return m.held
}

// acknowledge counts what an acknowledged publication carries.
func (m *measurement) acknowledge(controls *proof.Controls) {
	m.served = controls
}
