//go:build darwin || linux

package mutation

import (
	"context"
	"slices"

	"github.com/legrch/farol/pkg/descriptor"
)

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
