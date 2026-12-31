package client

import "context"

// Sender gives one queued turn its page and has its message sent once. Without a
// free page the turn stays queued, which is no error.
type Sender interface {
	Send(ctx context.Context, handle string) error
}
