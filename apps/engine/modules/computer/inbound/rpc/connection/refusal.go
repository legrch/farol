package connection

import (
	"context"
	"errors"

	"github.com/legrch/farol/pkg/envelope"
)

// codeRepeated answers an operation ID already spent: what that operation did is
// not known here.
const codeRepeated = "computer_connection_repeated"

// errRequest is a request that the wire admits and the commands do not.
var errRequest = errors.New("invalid request of a connector command")

// refusal passes every other failure on: what the call did is then not known.
func refusal(err error) (*envelope.Outcome, error) {
	if errors.Is(err, errRequest) {
		return envelope.InvalidRequest()
	}
	return nil, err
}

// ended answers a call that ended before the owner was asked. A command's
// operation ID is spent by then, so what became of it is not known by it.
func ended[Body any](*Body) error {
	return context.Canceled
}
