package task

import (
	"errors"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

// Kept is what the journal has of an effect.
type Kept uint8

const (
	Unsettled Kept = iota
	Settled
	Nothing
)

// Journaled is what the journal holds of one operation.
type Journaled struct {
	Receipt Receipt
	Settled bool
}

// Outcome tells what became of an effect whose answer was not a known one. Only
// the journal can say that nothing did: an error of the way there is a refusal
// when it has no such operation, which is nil here. Lookup is the error of
// asking it, and abandoned says the way there was cancelled or ran out of time.
func Outcome(err error, operation *Journaled, lookup error, abandoned bool) (Receipt, Kept, error) {
	switch {
	case lookup != nil || operation == nil && err == nil:
		return Receipt{}, Unsettled, domain.ErrUnknown
	case operation == nil:
		if errors.Is(err, domain.ErrUnknown) || abandoned {
			err = domain.ErrUnavailable
		}
		return Receipt{}, Nothing, err
	case !operation.Settled:
		return Receipt{State: Uncertain}, Unsettled, nil
	}
	return operation.Receipt, Settled, nil
}
