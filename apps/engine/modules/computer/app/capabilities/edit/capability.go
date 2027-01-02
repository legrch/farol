// Package edit owns the one attempt and observation of a Settings edit over the
// ledger. It owns no engine: that stays behind a port.
package edit

import (
	"context"
	"errors"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

const pathBytes = 4096

var errResultCrossed = errors.New("settings_mutation_result_crossed")

// Deps are the edits' ports.
type Deps struct {
	Ledger repoport.SettingsLedger
	// Renew refreshes the current approval.
	Renew func(context.Context) error
	// Engine is asked at every edit and observation, so the owner's identity and
	// clock are the ones its root holds then.
	Engine func() capabilityport.SettingsEngine
	// Sizes counts the encoded request. It is asked at every edit: an owner that
	// lost its digester refuses one before the ledger is asked, and still answers
	// what became of an earlier one.
	Sizes func() clientport.MutationDigester
	// Valid accepts an identifier.
	Valid func(string) bool
}

// Capability is the one owner of the Settings edits over one ledger. Production
// reaches it only through the delivery, which saves the pending publication
// first. It holds no state, and one without its ports refuses.
type Capability struct {
	d Deps
}

var _ capabilityport.SettingsEdits = (*Capability)(nil)

// New returns the owner over d.
func New(d Deps) *Capability {
	return &Capability{d: d}
}

// open reports a call that may be judged at all.
func (e *Capability) open(ctx context.Context) bool {
	return e.d.Ledger != nil && e.d.Renew != nil && e.d.Engine != nil && e.d.Sizes != nil && e.d.Valid != nil && ctx != nil && ctx.Err() == nil
}

func invalid() error {
	return authority.Fail("COMPUTER_INVALID_REQUEST", "contract")
}

func bounded(text string, least, most int) bool {
	return len(text) >= least && len(text) <= most
}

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
