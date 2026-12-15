package stop

import (
	"errors"

	journal "github.com/legrch/farol/modules/computer/domain/journal"
	"github.com/legrch/farol/transport/desktop"
)

// outcome maps the closed Stop refusals to their outcome codes; any other
// result or failure keeps the generic desktop mapping.
func outcome(value any, err error) (*desktop.Outcome, error) {
	switch {
	case errors.Is(err, journal.ErrStopRefused):
		return &desktop.Outcome{Status: "refused", Code: "computer_stop_refused"}, nil
	case errors.Is(err, journal.ErrStopPending):
		return &desktop.Outcome{Status: "refused", Code: "computer_stop_pending"}, nil
	case errors.Is(err, journal.ErrStopCapacity):
		return &desktop.Outcome{Status: "refused", Code: "computer_stop_capacity"}, nil
	default:
		return desktop.Result(value, err)
	}
}
