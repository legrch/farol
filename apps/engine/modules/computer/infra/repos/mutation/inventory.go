//go:build darwin || linux

package mutation

import (
	"context"
	"slices"

	"github.com/legrch/farol/pkg/descriptor"
)

// InspectFreshProcesses borrows this already-held writer lock and existing
// record reader. It performs no recovery, PID lookup, write or state transition.
// It streams the namespace, so neither the number nor the size of retained
// records can refuse it; every record is decoded and bound to its group, and a
// last listing requires the same unchanged files. A record is read once, and
// once more only where it had changed just before.
func (r *Repository) InspectFreshProcesses(ctx context.Context, selection SettledSelection) (bool, error) {
	return r.inspectProcessHistoryStream(ctx, selection, nil)
}

// borrowDisk returns a copy of the repository's already-held disk, with the
// pins of the state root and mutations directory captured now, after the
// writer's own allowed lock creation. The copy owns no descriptor. The caller
// holds r.mu.
func (r *Repository) borrowDisk(ctx context.Context) (*disk, error) {
	if err := r.ready(ctx); err != nil {
		return nil, err
	}
	d, ok := r.disk.(*disk)
	if !ok {
		return nil, unavailable()
	}
	// Borrow the same descriptors. Capture current versions after the writer's
	// own allowed lock creation; identity/mode continuity was checked by ready.
	copy := *d
	copy.pins = slices.Clone(d.pins)
	for n := len(copy.pins) - 2; n < len(copy.pins); n++ {
		var err error
		copy.pins[n].initial, err = descriptor.Stat(copy.pins[n].fd)
		if err != nil {
			return nil, unavailable()
		}
	}
	return &copy, nil
}
