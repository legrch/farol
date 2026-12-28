package settings

import "github.com/legrch/farol/apps/engine/modules/computer/domain/document"

// Control is the proof of one further control of a Codex.
type Control struct{ Kind, Protocol, BaseSchemaSHA256, SchemaSHA256 string }

// Controls is what one check proved of the further controls of its Codex file. No
// saved form has a place for it: it travels beside the settings, to whoever stops
// or tells a task. One that proves neither control still says that this file was
// asked.
type Controls struct {
	ExecutableSHA256   string
	Message, Interrupt *Control
	// MessageLacking says that this Codex lacks what a message needs.
	MessageLacking bool
}

// ControlsOf reads what the input of a checked host says of them, nil where it
// says nothing.
func ControlsOf(checked *document.Object) (*Controls, error) {
	stated := checked.At("taskControls")
	if stated == nil {
		return nil, nil
	}
	controls, err := as[Controls](stated)
	if err != nil {
		return nil, err
	}
	controls.ExecutableSHA256 = checked.Text("executableSha256")
	return &controls, nil
}

// Same reports two measurements that say the same. No measurement is not one that
// proved nothing.
func (c *Controls) Same(other *Controls) bool {
	if c == nil || other == nil {
		return c == other
	}
	return c.ExecutableSHA256 == other.ExecutableSHA256 && c.MessageLacking == other.MessageLacking &&
		c.Message.same(other.Message) && c.Interrupt.same(other.Interrupt)
}

func (c *Control) same(other *Control) bool {
	if c == nil || other == nil {
		return c == other
	}
	return *c == *other
}

// Codex names one Codex file.
type Codex struct{ ExecutablePath, ExecutableSHA256 string }

// ChosenCodex is the file the saved settings chose for the tasks, nil where they
// have no route or its check does not stand.
func ChosenCodex(saved *document.Object) *Codex {
	if saved == nil || saved.Get("nativeHosts.taskRoute") == nil || saved.Get("nativeHosts.codex.localVerification") == nil {
		return nil
	}
	return &Codex{ExecutablePath: saved.Text("nativeHosts.codex.executablePath"), ExecutableSHA256: saved.Text("nativeHosts.codex.executableSha256")}
}

// Rechecks reports a check of the very Codex that is saved. The version, protocol
// and schema have to be the saved ones too: a launcher script keeps its bytes while
// the program behind it becomes another one.
func Rechecks(saved, checked *document.Object) bool {
	for _, key := range []string{"executablePath", "executableSha256", "version", "protocol", "schemaSha256"} {
		if checked.Text(key) != saved.Text("nativeHosts.codex."+key) {
			return false
		}
	}
	return true
}
