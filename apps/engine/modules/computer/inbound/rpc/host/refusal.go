package host

import (
	"context"
	"errors"

	"github.com/legrch/farol/pkg/envelope"
)

// errRequest is a request that the wire admits and the facts' owner does not.
var errRequest = errors.New("invalid request of the desktop's facts")

// refusal passes every other failure on: what the call did is then not known.
func refusal(err error) (*envelope.Outcome, error) {
	if errors.Is(err, errRequest) {
		return envelope.InvalidRequest()
	}
	return nil, err
}

// ended answers a call that ended before the owner was asked. Its operation ID
// is spent by then.
func ended[Body any](*Body) error {
	return context.Canceled
}
