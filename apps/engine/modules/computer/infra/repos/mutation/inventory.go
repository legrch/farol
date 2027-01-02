//go:build darwin || linux

package mutation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/disk"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/fault"
)

// borrowDisk returns a copy of the repository's already-held disk, with the
// pins of the state root and mutations directory captured now, after the
// writer's own allowed lock creation. The copy owns no descriptor. The caller
// holds r.mu.
func (r *Repo) borrowDisk(ctx context.Context) (*disk.Disk, error) {
	if err := r.ready(ctx); err != nil {
		return nil, err
	}
	d, ok := r.disk.(*disk.Disk)
	if !ok {
		return nil, fault.Unavailable()
	}
	return d.Borrow()
}
