package lifecycle

import (
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
)

// The methods of the port name the failures that lose nothing in the port's
// words.

func busy(err error) error {
	return known(err, domain.ErrLifecycleBusy, capabilityport.ErrBusy)
}

// known makes err also the port's sentinel when it is code, and leaves every
// other error as it is.
func known(err, code, sentinel error) error {
	if !errors.Is(err, code) {
		return err
	}
	return classified{
		error:    err,
		sentinel: sentinel,
	}
}

// classified reads as the original error, which stays reachable.
type classified struct {
	error
	sentinel error
}

func (c classified) Unwrap() []error {
	return []error{c.sentinel, c.error}
}
