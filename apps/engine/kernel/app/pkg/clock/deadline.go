package clock

import (
	"context"
	"time"
)

// Deadlines bounds work by a duration or an absolute time.
type Deadlines interface {
	WithTimeout(context.Context, time.Duration) (context.Context, context.CancelFunc)
	WithDeadline(context.Context, time.Time) (context.Context, context.CancelFunc)
}
