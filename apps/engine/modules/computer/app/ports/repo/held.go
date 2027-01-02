package repo

import "github.com/legrch/farol/apps/engine/modules/computer/domain/settings"

// HeldMark is the durable mark, beside the settings document, of access that is
// held. It only ever takes away: nothing is served because of what it says.
type HeldMark interface {
	// ReadHeld answers what the mark holds. One that cannot be read, or says what
	// this reader does not know, is held as unknown.
	ReadHeld() settings.HeldAccess
	// SaveHeld replaces the mark. After an error it may hold either.
	SaveHeld(settings.HeldAccess) error
	// DeleteHeld ends the mark, and does nothing where there is none.
	DeleteHeld() error
}
