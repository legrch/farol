package selftest

import (
	"context"
	"errors"

	"github.com/legrch/farol/pkg/envelope"
)

var (
	// errRequest is a request that the wire admits and the self-test does not.
	errRequest = errors.New("invalid request of the self-test")
	// errUnavailable is a missing slot, store or disclosure.
	errUnavailable = errors.New("self-test authority store unavailable")
	// errRefused is a selection the self-test service refused.
	errRefused = errors.New("self-test selection refused")
	// errMarker and errReservation are a marker and a reservation that were not
	// admitted now. Neither is tried again.
	errMarker      = errors.New("self-test marker not admitted now")
	errReservation = errors.New("self-test reservation not admitted now")
)

var refusals = []struct {
	is           error
	status, code string
}{
	{errUnavailable, "unavailable", "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"},
	{errRefused, "refused", "COMPUTER_SELFTEST_UNAVAILABLE"},
	{errMarker, "unknown", "COMPUTER_SELFTEST_MARKER_UNKNOWN"},
	{errReservation, "unknown", "COMPUTER_SELFTEST_RESERVATION_UNKNOWN"},
}

// refusal passes every other failure on: what the call did is then not known.
func refusal(err error) (*envelope.Outcome, error) {
	if errors.Is(err, errRequest) {
		return envelope.InvalidRequest()
	}
	for _, r := range refusals {
		if errors.Is(err, r.is) {
			return &envelope.Outcome{Status: r.status, Code: r.code}, nil
		}
	}
	return nil, err
}

// ended answers a call that ended before the method began: no slot was asked.
func ended[Body any](*Body) error { return context.Canceled }
