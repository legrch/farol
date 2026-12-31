package launch

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/pkg/envelope"
)

// refusal answers a classified failure with its own status and code. Any other
// one stays an error: what the call did is then not known.
func refusal(err error) (*envelope.Outcome, error) {
	var known *failure.Error
	if !errors.As(err, &known) {
		return nil, err
	}
	status := "unknown"
	switch failure.Of(err) {
	case failure.Refused:
		status = "refused"
	case failure.Unavailable:
		status = "unavailable"
	}
	return &envelope.Outcome{Status: status, Code: known.Code()}, nil
}

// ended answers a call that ended before an owner was asked: nothing was done.
func ended[Body any](*Body) error {
	return context.Canceled
}
