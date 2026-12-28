// Package edit owns one Settings edit and its observation: the order of the
// early check, the approval renewal, the bounds, the admission, the validation,
// the authority and the execution, what settles the ledger record and which
// answer is disclosed. The ledger and the owner engine stay behind ports.
package edit

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

var (
	// errAttemptConsumed is every refusal to start an attempt. It is
	// deliberately unclassified, so no adapter reads it as a refusal that may be
	// retried.
	errAttemptConsumed = errors.New("settings_mutation_attempt_consumed")
	errResultCrossed   = errors.New("settings_mutation_result_crossed")
)

// Dependencies are the edits' ports.
type Dependencies struct {
	Ledger repo.SettingsLedger
	// Renew refreshes the current approval.
	Renew func(context.Context) error
	// Engine is asked at every edit and observation, so the owner's identity and
	// clock are the ones its root holds then.
	Engine func() capability.SettingsEngine
	// Sizes counts the encoded request. It is asked at every edit: an owner that
	// lost its digester refuses one before the ledger is asked, and still answers
	// what became of an earlier one.
	Sizes func() client.MutationDigester
	// Valid accepts an identifier.
	Valid func(string) bool
}

// Edits is the one owner of the Settings edits over one ledger. Production
// reaches it only through the delivery, which saves the pending publication
// first. It holds no state, and one without its ports refuses.
type Edits struct{ d Dependencies }

var _ capability.EditOutcomes = (*Edits)(nil)

// New returns the owner over d.
func New(d Dependencies) *Edits { return &Edits{d: d} }

// open reports a call that may be judged at all.
func (e *Edits) open(ctx context.Context) bool {
	return e.d.Ledger != nil && e.d.Renew != nil && e.d.Engine != nil && e.d.Sizes != nil && e.d.Valid != nil && ctx != nil && ctx.Err() == nil
}

func invalid() error { return authority.Fail("COMPUTER_INVALID_REQUEST", "contract") }

func inProgress() error { return authority.Fail("COMPUTER_MUTATION_IN_PROGRESS", "operation-store") }

// disclosed is the answer of the engine only when it is the exact one asked for.
func disclosed(asked mutation.Asked, out *mutation.Outcome, err error) (*mutation.Outcome, error) {
	if err != nil {
		return nil, err
	}
	if !out.Answers(asked) {
		return nil, errResultCrossed
	}
	return out, nil
}
