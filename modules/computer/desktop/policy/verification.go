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
// Codex, for the publications that follow. Nothing of it is saved: a restart
// forgets it until the host is checked again. A nil one, and one that was not
// enabled, holds nothing. A measurement that proves neither control is held
// too: it says which Codex was asked.
type Measured struct {
	mu           sync.Mutex
	enabled      bool
	held, served *wire.TaskSourceControls
}

// Enable lets the measurements count. A launch that turned no task control on
// leaves them out of every publication.
func (m *Measured) Enable(on bool) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.enabled = on
}

// read keeps what the input of a recorded host says was proven of it. An input
// that says nothing of the controls changes nothing.
func (m *Measured) read(asked Asked) {
	if m == nil || asked.Kind != hostKind {
		return
	}
	value, err := document.Decode(asked.Input)
	if err != nil {
		return
	}
	input, err := document.Input(asked.Kind, value)
	if err != nil {
		return
	}
	stated := input.At("taskControls")
	if stated == nil {
		return
	}
	next := &wire.TaskSourceControls{}
	if json.Unmarshal(document.Compact(stated), next) != nil {
		return
	}
	next.ExecutableSha256 = input.Text("executableSha256")
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.enabled {
		m.held = next
	}
}

// behind reports that the last publication carried other facts than are held.
func (m *Measured) behind() bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return !reflect.DeepEqual(m.held, m.served)
}

// publishing answers what a publication carries, and counts it as served.
func (m *Measured) publishing() *wire.TaskSourceControls {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.served = m.held
	return m.served
}
