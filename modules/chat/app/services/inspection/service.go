// Package inspection owns the sequences of Chat's native inspection and
// terminal-record commands: the read-only native state and terminated-profile
// inspections, and the durable terminal record of one original child. Effects
// stay behind Chat ports; Computer is reached only through its published
// closed inspections.
package inspection

import (
	"time"

	"github.com/legrch/farol/modules/chat/app/port"
	"github.com/legrch/farol/modules/chat/domain/recovery"
)

// Rules are the pure admission rules the commands share with their adapter,
// which refuses an inadmissible selection before any native effect.
type Rules struct {
	// Valid is the profile binding rule.
	Valid func(recovery.RecoveryProfile) bool
	// ValidID is the desktop wire's identifier rule.
	ValidID func(string) bool
	// BuildID is the running build. A terminated selection must name it, and
	// a terminal record binds it.
	BuildID string
}

// Dependencies are the Chat-owned ports of the inspection service.
type Dependencies struct {
	Profiles   port.RecoveryProfiles
	Namespaces port.RecoveryNamespaces
	Journals   port.RecoveryJournals
	Handoffs   port.TerminatedHandoffs
	Stores     port.RecoveryStores
	Recorders  port.HandoffRecorders
	Records    port.EmptyRecoveryRecordValidator
	// Computers reaches Computer only through its published closed inspections.
	Computers port.ComputerInspection
	Rules     Rules
	// Now is the clock the terminal record judges its reply's deadline on, the
	// one the command started that deadline from. Without it the record is
	// refused before any effect.
	Now func() time.Time
	// Invalid and Unavailable are the profile qualification's own refusals:
	// State returns Invalid for a missing or ended context and Unavailable
	// when a root changed under the observation.
	Invalid, Unavailable error
}

// Service runs the inspection and terminal-record sequences.
type Service struct{ deps Dependencies }

// New returns the inspection service over its ports.
func New(deps Dependencies) *Service { return &Service{deps: deps} }
