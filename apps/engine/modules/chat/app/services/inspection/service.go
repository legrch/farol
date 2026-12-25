// Package inspection owns the sequences of Chat's native inspection and
// terminal-record commands: the read-only native state and terminated-profile
// inspections, and the durable terminal record of one original child. Effects
// stay behind Chat ports; Computer is reached only through its published
// closed inspections.
package inspection

import (
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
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
	Profiles   client.RecoveryProfiles
	Namespaces client.RecoveryNamespaces
	Journals   repo.RecoveryJournals
	Handoffs   repo.TerminatedHandoffs
	Stores     repo.RecoveryStores
	Recorders  capability.HandoffRecorders
	Records    capability.EmptyRecoveryRecordValidator
	// Computers reaches Computer only through its published closed inspections.
	Computers peer.ComputerInspection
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
