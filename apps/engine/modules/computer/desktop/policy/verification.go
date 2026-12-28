package policy

import (
	"encoding/json"
	"reflect"
	"sync"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	wire "github.com/legrch/farol/gen/desktop/v1"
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
	owed         func() bool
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

// Owe has a check asked for also where nothing is published: unfinished says that
// the journal holds a task the owner may have to stop. It is asked once, when the
// first state needs it.
func (m *Measured) Owe(unfinished func() bool) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.owed = sync.OnceValue(unfinished)
}

// wanted reports that something would use a measurement: a launch that may
// control tasks publishes it, and one that may not still has the owner's stop of
// an unfinished handoff task, its only reader there.
func (m *Measured) wanted() bool {
	m.mu.Lock()
	enabled, owed := m.enabled, m.owed
	m.mu.Unlock()
	return enabled || owed != nil && owed()
}

// unproven names the Codex the saved document chose for its tasks, where a
// measurement of it is wanted and none is held. The desktop checks it by itself.
func (m *Measured) unproven(saved *document.Object) *wire.SettingsDocumentUnproven {
	if m == nil || saved == nil || saved.Get("nativeHosts.taskRoute") == nil || saved.Get("nativeHosts.codex.localVerification") == nil {
		return nil
	}
	chosen := &wire.SettingsDocumentUnproven{ExecutablePath: saved.Text("nativeHosts.codex.executablePath"), ExecutableSha256: saved.Text("nativeHosts.codex.executableSha256")}
	if held := m.Held(); held != nil && held.ExecutableSha256 == chosen.ExecutableSha256 || !m.wanted() {
		return nil
	}
	return chosen
}

// recheck takes the measurement of a check nobody asked for, only of the file the
// saved document chose and only where none of it is held: one an owner's check
// took meanwhile stands. The version, protocol and schema have to be the saved
// ones too, as for the owner's check: a launcher script keeps its bytes while
// the program behind it becomes another one. The caller holds the owner's turn.
func (m *Measured) recheck(saved *document.Object, asked service.Asked) bool {
	chosen := m.unproven(saved)
	if chosen == nil {
		return false
	}
	value, err := document.Decode(asked.Input)
	if err != nil {
		return false
	}
	input, err := document.Input(asked.Kind, value)
	if err != nil || input.Text("executablePath") != chosen.ExecutablePath || input.Text("executableSha256") != chosen.ExecutableSha256 {
		return false
	}
	for _, key := range []string{"version", "protocol", "schemaSha256"} {
		if input.Text(key) != saved.Text("nativeHosts.codex."+key) {
			return false
		}
	}
	m.read(asked)
	held := m.Held()
	return held != nil && held.ExecutableSha256 == chosen.ExecutableSha256
}

// read takes what the input of a host record says was proven of it, so that the
// publication of that record carries it. An input that says nothing of the
// controls changes nothing, and undo is nil. The measurement counts only if the
// record is written: undo takes it back otherwise.
func (m *Measured) read(asked service.Asked) (undo func()) {
	if m == nil || asked.Kind != hostKind {
		return nil
	}
	value, err := document.Decode(asked.Input)
	if err != nil {
		return nil
	}
	input, err := document.Input(asked.Kind, value)
	if err != nil {
		return nil
	}
	stated := input.At("taskControls")
	if stated == nil {
		return nil
	}
	next := &wire.TaskSourceControls{}
	if json.Unmarshal(document.Compact(stated), next) != nil {
		return nil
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

// offered is what a publication made now carries.
func (m *Measured) offered() *wire.TaskSourceControls {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.enabled {
		return nil
	}
	return m.held
}

// carried counts what an acknowledged publication carries.
func (m *Measured) carried(controls *wire.TaskSourceControls) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.served = controls
}
