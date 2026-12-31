package audit

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/operations"
	"github.com/legrch/farol/pkg/envelope"
)

// errRequest is a request that the wire admits and this peer may not make.
var errRequest = errors.New("invalid request of the operations log")

// refusal answers a classified failure with its own status and code. Any other
// one stays an error: what the call did is then not known.
func refusal(err error) (*envelope.Outcome, error) {
	switch {
	case errors.Is(err, errRequest):
		return envelope.InvalidRequest()
	case errors.Is(err, operations.ErrStalled):
		return &envelope.Outcome{Status: "unknown", Code: operations.ErrStalled.Code()}, nil
	}
	return envelope.Result(nil, err)
}

// ended answers a read whose caller left before the log was asked: nothing was
// done. A write is begun all the same.
func ended[Body any](*Body) error {
	return context.Canceled
}
