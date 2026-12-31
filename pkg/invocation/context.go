package invocation

import (
	"context"

	"connectrpc.com/connect/v2"
)

// operationHeader carries the operation ID of an effect beside its request: a
// contract describes what is asked, and the ID names the asking.
const operationHeader = "Operation-Id"

// Operation is the operation ID of the call that ctx belongs to, or "" for a
// read. It is what the caller sent: a method that keeps it judges its form.
func Operation(ctx context.Context) string {
	info, ok := connect.CallInfoForServerContext(ctx)
	if !ok {
		return ""
	}
	return info.RequestHeader().Get(operationHeader)
}

type endingKey struct{}

// Ending is closed when the connection that the call of ctx came over is being
// stopped. It is nil, which never ends, for a method that is not served with
// Settles.
func Ending(ctx context.Context) <-chan struct{} {
	ending, _ := ctx.Value(endingKey{}).(<-chan struct{})
	return ending
}

type connectionKey struct{}

// Connection is the context of the connection that the call of ctx came over: every
// call of one connection has the same one, it ends with the connection, and ctx may
// end before it. It is nil for a method that is not served with Connected.
func Connection(ctx context.Context) context.Context {
	connection, _ := ctx.Value(connectionKey{}).(context.Context)
	return connection
}
