package invocation

import (
	"errors"

	"github.com/legrch/farol/pkg/envelope"
)

// ErrRequest is a request that the wire admits and the commands do not.
var ErrRequest = errors.New("invalid request of a command")

// Refused is the Failed of methods whose only refusal is ErrRequest. Every other
// failure passes on: what the call did is then not known.
func Refused(err error) (*envelope.Outcome, error) {
	if errors.Is(err, ErrRequest) {
		return envelope.InvalidRequest()
	}
	return nil, err
}
