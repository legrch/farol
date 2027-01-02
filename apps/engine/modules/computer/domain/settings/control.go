package settings

import "github.com/legrch/farol/apps/engine/modules/computer/domain/document"

// Control is the proof of one further control of a Codex.
type Control struct {
	Kind             string
	Protocol         string
	BaseSchemaSHA256 string
	SchemaSHA256     string
}

// Controls is what one check proved of the further controls of its Codex file. No
// saved form has a place for it: it travels beside the settings, to whoever stops
// or tells a task. One that proves neither control still says that this file was
// asked.
type Controls struct {
	ExecutableSHA256 string
	Message          *Control
	Interrupt        *Control
	// MessageLacking says that this Codex lacks what a message needs.
	MessageLacking bool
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
type Codex struct {
	ExecutablePath   string
	ExecutableSHA256 string
}

// ChosenCodex is the file the saved settings chose for the tasks, nil where they
// have no route or its check does not stand.
func ChosenCodex(saved *document.Object) *Codex {
	if saved == nil || saved.Get("nativeHosts.taskRoute") == nil || saved.Get("nativeHosts.codex.localVerification") == nil {
		return nil
	}
	return &Codex{
		ExecutablePath:   saved.Text("nativeHosts.codex.executablePath"),
		ExecutableSHA256: saved.Text("nativeHosts.codex.executableSha256"),
	}
}

// Unmeasured is the Codex that saved chose, nil where held is a measurement of it.
func Unmeasured(saved *document.Object, held *Controls) *Codex {
	chosen := ChosenCodex(saved)
	if chosen == nil || held != nil && held.ExecutableSHA256 == chosen.ExecutableSHA256 {
		return nil
	}
	return chosen
}

// Checked is what one check found of a Codex file: the file it ran, what that said
// of itself and what it proves.
type Checked struct {
	Codex
	Version      string
	Protocol     string
	SchemaSHA256 string
	Capabilities Capabilities
	// Handoff and Followup are the two parts of a Task source.
	Handoff  Proof
	Followup Proof
	Controls Controls
}

// SchemaRefusal is the first proof that refused a Codex file, and its closed code.
type SchemaRefusal struct {
	Proof string
	Code  string
}

// Rechecks reports a check of the very Codex that is saved, with controls of that
// file. The version, protocol and schema have to be the saved ones too: a launcher
// script keeps its bytes while the program behind it becomes another one.
func Rechecks(saved *document.Object, checked Checked) bool {
	for key, found := range map[string]string{
		"executablePath":   checked.ExecutablePath,
		"executableSha256": checked.ExecutableSHA256,
		"version":          checked.Version,
		"protocol":         checked.Protocol,
		"schemaSha256":     checked.SchemaSHA256,
	} {
		if found == "" || found != saved.Text("nativeHosts.codex."+key) {
			return false
		}
	}
	return checked.Controls.ExecutableSHA256 == checked.ExecutableSHA256
}
