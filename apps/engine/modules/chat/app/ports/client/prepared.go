package client

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
)

// ReadTasks holds the one prepared task as the read-only operation uses it. It
// has no copy and no record in the ledger.
type ReadTasks interface {
	// Prepare holds the task beside the preview shown and names when it is over.
	Prepare(ctx context.Context, id, shown, workspace string, facts task.Facts) (until time.Time, err error)
	// Judge is why the task may not be sent under these facts, if so.
	Judge(ctx context.Context, id string, facts task.Facts) (task.Verdict, error)
	Forget(ctx context.Context, id string) error
}

// Sender gives one queued turn its page and has its message sent once. Not sent:
// no page is free and the turn stays queued.
type Sender interface {
	Send(ctx context.Context, handle string) (sent bool, err error)
}
