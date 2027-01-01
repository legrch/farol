package gate

import "context"

// Wait is true once done is closed. One already closed wins over an ended ctx.
func Wait(ctx context.Context, done <-chan struct{}) bool {
	if Closed(done) {
		return true
	}
	select {
	case <-done:
		return true
	case <-ctx.Done():
		return Closed(done)
	}
}

// Closed reports whether the completion signal has arrived.
func Closed(done <-chan struct{}) bool {
	select {
	case <-done:
		return true
	default:
		return false
	}
}
