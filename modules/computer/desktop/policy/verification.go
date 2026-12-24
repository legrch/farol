package policy

import (
	"encoding/json"
	"reflect"
	"sync"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/domain/document"
)

// hostKind records what the desktop measured of its Codex.
const hostKind = "codexHost"

// Measured holds what the desktop last proved of the further controls of its
// Codex: for the owner of the tasks, and for the publications that follow where
// the launch enabled them. Nothing of it is saved: a restart forgets it until
// the host is checked again. A nil one holds nothing. A measurement that proves
// neither control is held too: it may say that Codex lacks the message proof.
type Measured struct {
	mu           sync.Mutex
	enabled      bool
	held, served *wire.TaskSourceControls
}

// Enable lets the measurements travel. A launch that turned no task control on
// leaves them out of every publication.
func (m *Measured) Enable(on bool) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.enabled = on
}

// read takes what the input of a host record says was proven of it, so that the
// publication of that record carries it. An input that says nothing of the
// controls changes nothing. The measurement counts only if the record is
// written: undo takes it back otherwise.
func (m *Measured) read(asked Asked) (undo func()) {
	undo = func() {}
	if m == nil || asked.Kind != hostKind {
		return undo
	}
	value, err := document.Decode(asked.Input)
	if err != nil {
		return undo
	}
	input, err := document.Input(asked.Kind, value)
	if err != nil {
		return undo
	}
	stated := input.At("taskControls")
	if stated == nil {
		return undo
	}
	next := &wire.TaskSourceControls{}
	if json.Unmarshal(document.Compact(stated), next) != nil {
		return undo
	}
	next.ExecutableSha256 = input.Text("executableSha256")
	m.mu.Lock()
	defer m.mu.Unlock()
	previous := m.held
	m.held = next
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		// A later record's measurement is its own to take back.
		if m.held == next {
			m.held = previous
		}
	}
}

// Held is the last measurement, also of a launch that publishes none. It is nil
// before the first.
func (m *Measured) Held() *wire.TaskSourceControls {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.held
}

// behind reports that the last publication carried other facts than are held.
func (m *Measured) behind() bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.enabled && !reflect.DeepEqual(m.held, m.served)
}

// publishing answers what a publication carries, and counts it as served.
func (m *Measured) publishing() *wire.TaskSourceControls {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.enabled {
		return nil
	}
	m.served = m.held
	return m.served
}
