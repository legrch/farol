//go:build darwin || linux

package daemon

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// Same measures the names again: the proven executable was the one that ran, and
// the one behind the socket was the one that answered.
func (c *connection) Same(ctx context.Context) error {
	if ctx.Err() != nil {
		return failure(codex.RouteUnavailable)
	}
	socket, err := c.owner.socket(c.host.Socket)
	if err != nil {
		return err
	}
	if socket != c.socket {
		return failure(codex.SocketInvalid)
	}
	if stamp, err := stamped(c.host.Executable); err != nil || stamp != c.stamp {
		return failure(codex.RouteUnavailable)
	}
	return nil
}
