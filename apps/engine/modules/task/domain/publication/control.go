package publication

import "github.com/legrch/farol/apps/engine/kernel/domain/digest"

const (
	messageKind   = "codex-message-schema/v1"
	interruptKind = "codex-interrupt-schema/v1"
)

// Controls is one measurement of an executable. One that proves
// neither control still says that this file was asked.
type Controls struct {
	ExecutableSHA256 string
	Message          *Control
	Interrupt        *Control
	// MessageLacking says that this executable lacks what a message needs.
	MessageLacking bool
}

// Control is the independent schema witness of one further
// control, measured by this run of the desktop and saved nowhere.
type Control struct {
	Kind             string
	Protocol         string
	BaseSchemaSHA256 string
	SchemaSHA256     string
}

// WellFormed reports a measurement in the form a check of the host gives it,
// also one of another executable. No measurement is well formed.
func (in *Controls) WellFormed() bool {
	if in == nil {
		return true
	}
	for _, control := range []*Control{in.Message, in.Interrupt} {
		// Either kind stands in either place: the join leaves out a crossed one.
		if control != nil && (control.Kind != messageKind && control.Kind != interruptKind ||
			!verifyWitness(control.Protocol, control.BaseSchemaSHA256, control.SchemaSHA256)) {
			return false
		}
	}
	return digest.Valid(in.ExecutableSHA256)
}

func verifyWitness(spoken, base, schema string) bool {
	return spoken == protocol && digest.Valid(base) && digest.Valid(schema)
}
