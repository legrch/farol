package launch

import "context"

// ended answers a call that ended before an owner was asked: nothing was done.
func ended[Body any](*Body) error {
	return context.Canceled
}
