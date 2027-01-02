//go:build darwin || linux

package disk

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/fault"

	"github.com/legrch/farol/pkg/descriptor"
)

// NativeSettledObservation is the held directory as one inspection sees it.
type NativeSettledObservation struct {
	D   *Disk           `json:"-"`
	Ctx context.Context `json:"-"` // optional cancellation for borrowed fresh inspection
}

func (o *NativeSettledObservation) check() error {
	d := o.D
	if o.Ctx != nil && o.Ctx.Err() != nil {
		return fault.Unavailable()
	}
	if d.Check() != nil {
		return fault.Unavailable()
	}
	// Ancestor path identities are pinned by d.check; the private state root,
	// mutations directory and lock must also retain their complete versions.
	for _, p := range d.pins[len(d.pins)-2:] {
		now, err := descriptor.Stat(p.fd)
		if err != nil || !descriptor.Stable(p.initial, now) {
			return fault.Unavailable()
		}
	}
	lock, err := descriptor.Stat(d.lock)
	if err != nil || lock.Size != 0 || !descriptor.Stable(d.lockIdentity, lock) {
		return fault.Unavailable()
	}
	return nil
}
