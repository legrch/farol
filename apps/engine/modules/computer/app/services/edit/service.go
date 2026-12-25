// Package edit owns one Settings edit and its observation: the order of the
// early check, the approval renewal, the admission, the validation, the
// authority and the execution, and what settles the ledger record. The
// ledger, the owner engine and the wire stay behind ports.
package edit

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

var errAttemptConsumed = errors.New("settings_mutation_attempt_consumed")

// Dependencies are the edit's ports.
type Dependencies struct {
	Ledger repo.SettingsLedger
	// Renew refreshes the current approval.
	Renew func(context.Context) error
	// Observer reads one original edit this lifetime keeps no record of. It
	// needs no current write authority.
	Observer func(operation string, generation uint64) (repo.SettingsObserver, error)
	// Invalid and InProgress are an observation's refusals in the caller's
	// terms.
	Invalid, InProgress func() error
}

// Service is the Settings edit over one owner's ledger. It holds no state.
type Service struct{ d Dependencies }

// New returns the service over d.
func New(d Dependencies) *Service { return &Service{d: d} }

// consumed is every refusal to start an attempt. It is deliberately
// unclassified, so no adapter reads it as a refusal that may be retried.
func consumed() error { return errAttemptConsumed }

// settled reports a durable terminal, the only outcome that lets a record
// retire.
func settled(answer *repo.SettingsAnswer, err error) bool {
	return err == nil && answer != nil && answer.Publication == "durable" && (answer.Phase == "completed" || answer.Phase == "failed")
}
