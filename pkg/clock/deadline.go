package clock

import (
	"context"
	"time"
)

func (System) WithTimeout(parent context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(parent, d)
}

func (System) WithDeadline(parent context.Context, end time.Time) (context.Context, context.CancelFunc) {
	return context.WithDeadline(parent, end)
}
