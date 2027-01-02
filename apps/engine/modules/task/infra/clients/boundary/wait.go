//go:build darwin || linux

package boundary

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

// Wait observes the original child exit or returns an unknown outcome.
func (p *nativeProcess) Wait(ctx context.Context) error {
	select {
	case <-p.done:
		if !p.exited {
			return domain.ErrUnknown
		}
		return nil
	case <-ctx.Done():
		return domain.ErrUnknown
	}
}
