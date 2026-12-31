package host

import "context"

// ended answers a call that ended before the owner was asked. Its operation ID
// is spent by then.
func ended[Body any](*Body) error {
	return context.Canceled
}
