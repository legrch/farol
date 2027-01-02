package delivery

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// FreezeForRetirement refuses every later call, then judges the lifetime. The
// freeze is permanent even when initialization fails. A nil Capability was never
// composed and owes nothing.
func (d *Capability) FreezeForRetirement(ctx context.Context) error {
	if d == nil {
		return nil
	}
	d.dependencies.Gate.Lock()
	defer d.dependencies.Gate.Unlock()
	d.frozen = true
	if err := d.initialize(ctx); err != nil {
		return err
	}
	return d.owner.freeze(ctx)
}

// freeze blocks new writes before checking this lifetime. ACK is
// delivery only; unresolved/restored/memory-only effects forbid clean retirement
// until the folder of each was checked after it or is no longer approved.
// This never retires the actual engine/journal; root must check that owner too.
func (s *owner) freeze(ctx context.Context) error {
	s.retired = true
	if s.publicationFence {
		return errFenced
	}
	uncertain := false
	for _, a := range s.attempts {
		switch {
		case a.uncertain:
			uncertain = uncertain || !a.over
		case !a.settled:
			return errEffectUnsettled
		}
	}
	if uncertain {
		if _, err := s.load(ctx); err != nil {
			return err
		}
	}
	for _, a := range s.attempts {
		if a.uncertain && !a.over {
			return errEffectUnsettled
		}
	}
	s.reread(ctx)
	return nil
}

// reread asks once more for the outcome of each uncertain attempt, and changes
// nothing that was offered. The owner of the edits keeps a record of its own for
// each and judges it after this: only a read that finds the durable end of the
// edit settles that, so an answer without one, or none, leaves it as it was.
func (s *owner) reread(ctx context.Context) {
	for _, a := range s.attempts {
		if a.uncertain {
			_, _ = s.outcomes.Observe(ctx, capabilityport.SettingsEditsObserveParams{
				Selected: s.selection(a.binding),
				Observation: capabilityport.EditObservation{
					WorkspaceID:  a.binding.WorkspaceID,
					RelativePath: a.binding.RelativePath,
				},
			})
		}
	}
}
