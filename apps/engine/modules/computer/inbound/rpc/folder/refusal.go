package folder

import (
	"context"
	"errors"

	"github.com/legrch/farol/pkg/envelope"
)

// codeRepeated answers an operation ID already spent, as the document's own
// effects do. It is no answer about what that operation did: the desktop reads
// it as unknown.
const codeRepeated = "settings_document_repeated"

// errRequest is a request that the wire admits and the commands do not.
var errRequest = errors.New("invalid request of a folder command")

// refusal passes every other failure on: what the call did is then not known.
func refusal(err error) (*envelope.Outcome, error) {
	if errors.Is(err, errRequest) {
		return envelope.InvalidRequest()
	}
	return nil, err
}

// ended answers a call that ended before the owner was asked. An effect's
// operation ID is spent by then, so what became of it is not known by it.
func ended[Body any](*Body) error {
	return context.Canceled
}
