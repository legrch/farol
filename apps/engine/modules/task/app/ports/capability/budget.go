package capability

import (
	"context"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
)

// Budget keeps the absolute deadline of a call. What Codex may use of it ends
// earlier than the call, which keeps the rest to settle and to answer in.
type Budget interface {
	// Effect bounds a change by the canonical decimal deadline, in Unix
	// milliseconds, that its caller fixed. One that does not read, has passed or is
	// too far is task.ErrInvalid, and a parent that has ended is
	// task.ErrUnavailable.
	Effect(parent context.Context, millis string) (context.Context, context.CancelFunc, error)
	// Execution is the part of ctx that Codex may use.
	Execution(ctx context.Context) (context.Context, context.CancelFunc)
	// Until keeps the execution of ctx inside a lease. It cancels nothing.
	Until(ctx context.Context, lease time.Time) context.Context
	// Provider keeps the selected provider inside the execution of each call.
	Provider(selected clientport.Provider) clientport.Provider
}
