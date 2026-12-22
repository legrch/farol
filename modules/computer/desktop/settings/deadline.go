package settings

import (
	"context"
	"strconv"
	"time"

	delivery "github.com/legrch/farol/modules/computer/app/services/settingsdelivery"
)

// callContext bounds one delivery call by the deadline its caller advertises:
// whole milliseconds that a JavaScript number holds exactly, still ahead and at
// most 15 seconds away.
func callContext(ctx context.Context, deadline string) (context.Context, context.CancelFunc, error) {
	if ctx == nil || ctx.Err() != nil {
		return nil, nil, delivery.ErrInvalid
	}
	n, err := strconv.ParseUint(deadline, 10, 64)
	if err != nil || n > 9007199254740991 {
		return nil, nil, delivery.ErrInvalid
	}
	until := time.UnixMilli(int64(n))
	if remaining := time.Until(until); remaining <= 0 || remaining > 15*time.Second {
		return nil, nil, delivery.ErrInvalid
	}
	call, cancel := context.WithDeadline(ctx, until)
	return call, cancel, nil
}
