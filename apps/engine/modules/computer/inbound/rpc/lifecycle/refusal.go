package lifecycle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

// ended answers a call that ended before the membership was asked as the
// membership answers a waiting read that ended: nothing was done.
func ended[Body any](*Body) error {
	return lifecycle.Refused(context.Canceled)
}
