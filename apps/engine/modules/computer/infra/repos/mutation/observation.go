//go:build darwin || linux

package mutation

import (
	"context"

	"github.com/legrch/farol/pkg/descriptor"
)

type nativeSettledObservation struct {
	d   *disk
	ctx context.Context // optional cancellation for borrowed fresh inspection
}

func (o *nativeSettledObservation) check() error {
	d := o.d
	if o.ctx != nil && o.ctx.Err() != nil {
		return unavailable()
	}
	if d.check() != nil {
		return unavailable()
	}
	// Ancestor path identities are pinned by d.check; the private state root,
	// mutations directory and lock must also retain their complete versions.
	for _, p := range d.pins[len(d.pins)-2:] {
		now, err := descriptor.Stat(p.fd)
		if err != nil || !descriptor.Stable(p.initial, now) {
			return unavailable()
		}
	}
	lock, err := descriptor.Stat(d.lock)
	if err != nil || lock.Size != 0 || !descriptor.Stable(d.lockIdentity, lock) {
		return unavailable()
	}
	return nil
}
