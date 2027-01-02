package fault

import (
	"errors"

	kernel "github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

// A current-consent refusal before rename is known and leaves Store usable for
// safe observation/retirement. This classification never covers an attempted
// publication or an error after it.
type PublicationRefusal struct {
	cause error
}

// RefusePublication is the refusal, before any rename, that cause made.
func RefusePublication(cause error) *PublicationRefusal {
	return &PublicationRefusal{cause: cause}
}

func (e *PublicationRefusal) Error() string {
	return Unavailable().Error()
}

func (e *PublicationRefusal) Unwrap() error {
	return errors.Join(Unavailable(), e.cause)
}

// Kind is Refused to keep the wire status refused with COMPUTER_AUTHORITY_STORE_UNAVAILABLE; changing it to Unavailable is a separate error-migration decision.
func (e *PublicationRefusal) Kind() kernel.Kind {
	if e == nil {
		return kernel.Unknown
	}
	return kernel.Refused
}
