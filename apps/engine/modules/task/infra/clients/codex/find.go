//go:build darwin || linux

package codex

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	domain "github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// Find is Ensure without a start. Without a server it answers false.
func (d *Daemon) Find(ctx context.Context, host client.CodexHost) (domain.Server, bool, error) {
	return d.share(ctx, host, false)
}
