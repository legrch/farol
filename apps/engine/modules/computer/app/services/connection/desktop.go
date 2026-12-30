package connection

import "context"

// Window reads the connection owner when a desktop callback arrives.
type Window func() *Service

// NotifyMoved ends the waits of the window: a file mark moved.
func (w Window) NotifyMoved() {
	_, _ = w().Moved(context.Background(), MovedCommand{})
}

// NotifyCommanded tells the connection's owner that a change of the
// authority begins, or that it was answered.
func (w Window) NotifyCommanded(ctx context.Context, answered bool) {
	_, _ = w().Commanded(context.WithoutCancel(ctx), CommandedCommand{Answered: answered})
}
