// Package fault names the failures of the access store.
package fault

import (
	"errors"

	kernel "github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

type storeFailure struct {
	cause error
}

func (e *storeFailure) Error() string {
	return Unavailable().Error()
}

func (e *storeFailure) Unwrap() error {
	return errors.Join(Unavailable(), e.cause)
}

// Kind is Refused to keep the wire status refused with COMPUTER_AUTHORITY_STORE_UNAVAILABLE; changing it to Unavailable is a separate error-migration decision.
func (e *storeFailure) Kind() kernel.Kind {
	if e == nil {
		return kernel.Unknown
	}
	return kernel.Refused
}

// Refuse is a refusal of the store that keeps its causes for Is and As.
func Refuse(causes ...error) error {
	return &storeFailure{cause: errors.Join(causes...)}
}

// Unavailable is the one refusal text of the access store.
func Unavailable() *domain.AuthorityFailure {
	return authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
}
