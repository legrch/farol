package repo

import "github.com/legrch/farol/apps/engine/modules/computer/domain/document"

// HeldAccess is what the owner took away while the saved settings may still
// grant it.
type HeldAccess struct {
	// Lowered are the documents as he lowered them, one for each such change.
	Lowered []*document.Object
	// Unknown says that something is held and nobody can say what.
	Unknown bool
}

// None reports that nothing is held.
func (h HeldAccess) None() bool { return !h.Unknown && len(h.Lowered) == 0 }

// HeldMark is the durable mark of it beside the settings document. It only ever
// takes away: nothing is served because of what it says.
type HeldMark interface {
	// Read answers what the mark holds. One that cannot be read, or says what
	// this reader does not know, is held as unknown.
	Read() HeldAccess
	// Write replaces the mark. After an error it may hold either.
	Write(HeldAccess) error
	// Remove ends the mark, and does nothing where there is none.
	Remove() error
}
