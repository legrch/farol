// Package signature asks the platform who signed a file.
package signature

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
)

var _ client.Signatures = Client{}

// Client runs the system's signature tool. Each run that does not end with
// success proves nothing.
type Client struct {
	run func(ctx context.Context, arguments []string) (string, bool)
}
