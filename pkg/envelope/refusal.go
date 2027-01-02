package envelope

import (
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

// Refusal is the outcome of a classified failure, its code kept also when what
// happened is unknown. The status is that of failure.Of, so a kind the wire has
// no word for is unknown. An error without a *failure.Error stays one.
func Refusal(err error) (*Outcome, error) {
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
	return &Outcome{
		Status: status,
		Code:   known.Code(),
	}, nil
}
