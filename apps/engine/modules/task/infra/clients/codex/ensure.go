//go:build darwin || linux

package codex

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	domain "github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// Ensure observes anew on every call. A caller that leaves ends only its own
// waiting, and one whose context has ended begins and joins nothing.
func (d *Daemon) Ensure(ctx context.Context, host client.CodexHost) (domain.Server, error) {
	server, _, err := d.share(ctx, host, true)
	return server, err
}
