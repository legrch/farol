package capability

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// StartSessions is the session as the bridge of a start asks it.
type StartSessions interface {
	Open(context.Context, connector.OpenCommand) (connector.Opened, error)
	Close(context.Context, connector.CloseCommand, func(string) (string, error)) (string, error)
	Settle(context.Context, bool) error
	OpenLimit(context.Context) (time.Time, bool, error)
}
