package repo

import "github.com/legrch/farol/apps/engine/modules/computer/domain/settings"

// HeldMark is the durable mark, beside the settings document, of access that is
// held. It only ever takes away: nothing is served because of what it says.
type HeldMark interface {
	// Read answers what the mark holds. One that cannot be read, or says what
	// this reader does not know, is held as unknown.
	Read() settings.HeldAccess
	// Write replaces the mark. After an error it may hold either.
	Write(settings.HeldAccess) error
	// Remove ends the mark, and does nothing where there is none.
	Remove() error
}
