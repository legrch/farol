package lifecycle

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
	"github.com/legrch/farol/pkg/envelope"
)

// refusal is the outcome of a classified failure, its code kept also when what
// happened is unknown. Any other failure stays an error.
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

// ended answers a call that ended before the membership was asked as the
// membership answers a waiting read that ended: nothing was done.
func ended[Body any](*Body) error {
	return domain.Refused(context.Canceled)
}
