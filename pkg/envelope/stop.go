package envelope

import "context"

type stopKey struct{}

// WithStop carries in a call's context what says whether a Stop stands against
// its connection, for a handler that still has something to send after the call
// was admitted.
func WithStop(ctx context.Context, stands func(context.Context) bool) context.Context {
	return context.WithValue(ctx, stopKey{}, stands)
}

// StopOf is that question for the call ctx was made for. Over a connection that
// carries none, no Stop stands.
func StopOf(ctx context.Context) func(context.Context) bool {
	if stands, ok := ctx.Value(stopKey{}).(func(context.Context) bool); ok {
		return stands
	}
	return func(context.Context) bool { return false }
}
