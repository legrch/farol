package selftest

import (
	"context"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// AdmitMarker admits the live marker permit of this execution. A restored
// marker is never a permit, and closing the runtime joins this original
// journal operation.
func (x *Execution) AdmitMarker(ctx context.Context, repo repoport.SelfTestMarkerRepository) bool {
	if x == nil || x.e == nil {
		return false
	}
	return x.e.admitMarker(ctx, repo)
}

// HasLiveMarker reports the marker permit admitted by AdmitMarker.
func (x *Execution) HasLiveMarker() bool {
	if x == nil || x.e == nil {
		return false
	}
	d := x.e
	d.gate.Lock()
	defer d.gate.Unlock()
	return d.markerAdmitted
}

func (d *execution) admitMarker(ctx context.Context, repo repoport.SelfTestMarkerRepository) bool {
	if ctx == nil || ctx.Err() != nil || repo == nil || d.preflight == nil || !d.binding.Valid() {
		return false
	}
	d.gate.Lock()
	if d.markerAttempted || d.started || d.reservationAttempted {
		d.gate.Unlock()
		return false
	}
	d.markerAttempted = true
	d.gate.Unlock()
	bounded, cancel := context.WithCancel(ctx)
	if !d.beginParent(cancel) {
		cancel()
		return false
	}
	uncertain := false
	released := false
	defer func() {
		cancel()
		if !released {
			d.finishParent(uncertain)
		}
	}()
	if d.preflight(bounded) != nil {
		return false
	}
	marker, err := mutation.RestoreSelfTestMarker(d.binding, mutation.SelfTestMarkerSelected)
	if err != nil {
		return false
	}
	uncertain = true
	result, err := repo.AdmitSelfTestMarker(bounded, marker)
	if err != nil || result.Status != repoport.MutationAdmitted || result.Record == nil || result.Record.Binding() != d.binding || result.Record.Phase() != mutation.SelfTestMarkerSelected || bounded.Err() != nil || d.preflight(bounded) != nil {
		return false
	}
	publish := func() { d.gate.Lock(); d.markerAdmitted = true; d.gate.Unlock() }
	out, _ := d.v.FinishMarker(bounded, FinishMarkerCommand{Publish: publish})
	if !out.Published {
		return false
	}
	released = true
	uncertain = false
	return true
}
