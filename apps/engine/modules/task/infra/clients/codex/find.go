//go:build darwin || linux

package codex

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// Find is Ensure without a start. Without a server it answers false.
func (d *Daemon) Find(ctx context.Context, host clientport.CodexHost) (codex.Server, bool, error) {
	return d.share(ctx, host, false)
}
