//go:build darwin || linux

package daemon

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// Ensure observes anew on every call. A caller that leaves ends only its own
// waiting, and one whose context has ended begins and joins nothing.
func (d *Daemon) Ensure(ctx context.Context, host clientport.CodexHost) (codex.Server, error) {
	server, _, err := d.share(ctx, host, true)
	return server, err
}
