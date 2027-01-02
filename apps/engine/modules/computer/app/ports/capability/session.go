package capability

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

type StartSessionsCloseParams struct {
	Command     connector.CloseCommand
	Acknowledge func(string) (string, error)
}

// StartSessions is the session as the bridge of a start asks it.
type StartSessions interface {
	Open(context.Context, connector.OpenCommand) (connector.Opened, error)
	Close(context.Context, StartSessionsCloseParams) (string, error)
	Settle(context.Context, bool) error
	// OpenLimit returns the next opening time, or nil if an Open is allowed now.
	OpenLimit(context.Context) (*time.Time, error)
}
