//go:build darwin || linux

package daemon

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// A missing server must stay stopped during observation.
func (d *Daemon) Find(ctx context.Context, host clientport.CodexHost) (*codex.Server, error) {
	server, found, err := d.share(ctx, host, false)
	if !found {
		return nil, err
	}
	return &server, err
}
