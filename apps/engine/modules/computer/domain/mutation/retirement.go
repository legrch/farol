package mutation

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

// ProcessRetirement leaves a failed drain on the shared operation ledger.
// A missing terminal record cannot authorize a second attempt.
func ProcessRetirement() error {
	code, source := Disclosed(nil)
	return &domain.MutationRefusal{
		Code:   code,
		Source: source,
		Retry:  "never",
	}
}
