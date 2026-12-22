package browser

import (
	"errors"
	"time"

	"github.com/legrch/farol/pkg/exchange"
)

var errDeadlineInvalid = errors.New("browser_deadline_invalid")

// Deadline admits a wire deadline the reciprocal exchange can honor: ahead of
// now and no further than the exchange kit allows.
func Deadline(deadline uint64) (time.Time, error) {
	value, err := exchange.Deadline(deadline)
	if err != nil {
		return time.Time{}, errDeadlineInvalid
	}
	return value, nil
}
