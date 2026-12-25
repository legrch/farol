package execution

import (
	"context"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
)

type RollbackCommand struct{}
type RollbackResult struct{ Result Result }

func (s *Service) Rollback(ctx context.Context, _ RollbackCommand) (*RollbackResult, error) {
	return s.rollback(ctx, nil, nil)
}

// The closed milestone retains its original observation through policy and
// passes that pair to the existing native identity checks. ReadPhase still
// seeds the original admitted writer CAS cursor; ReadJournal never replaces it.
func (s *Service) rollback(ctx context.Context, ready *Readiness, observation client.HelperInstallationObservation) (*RollbackResult, error) {
	o, err := s.operation(ctx, "rollback")
	if err != nil {
		return nil, err
	}
	if release.PredecessorStateUnqualified(o.request.Source.Version, o.request.Target.Version) {
		return nil, o.refuse("predecessor_state_unqualified")
	}
	phase := ""
	if err := o.call(false, func() error { var err error; phase, err = o.runtime.ReadPhase(o.ctx); return err }); err != nil {
		return nil, err
	}
	switch phase {
	case "verified", "completed", "launch_requested":
		o.phase = phase
	default:
		return nil, o.refuse("rollback_phase")
	}
	if ready != nil && phase != ready.phase {
		return nil, o.refuse("closed_rollback_pair_changed")
	}
	e, err := o.entries()
	if err != nil {
		return nil, err
	}
	if !owned(e.App) || !owned(e.Previous) || e.Staged.Present || e.Failed.Present || e.RejectedTarget.Present {
		return nil, o.refuse("rollback_pair")
	}
	if err := o.verify(client.EntryApp, o.request.Target); err != nil {
		return nil, err
	}
	if err := o.verify(client.EntryPrevious, o.request.Source); err != nil {
		return nil, err
	}
	if ready != nil {
		if e != ready.entries {
			return nil, o.refuse("closed_rollback_pair_changed")
		}
		if err := ready.Recheck(ctx, observation); err != nil {
			return nil, err
		}
		// Keep these original identities even across later fences and writes.
		e = ready.entries
	}
	if err := o.write("rollback_started"); err != nil {
		return nil, err
	}
	if err := o.fence(); err != nil {
		return nil, err
	}
	if err := o.exchange(client.EntryApp, client.EntryPrevious, e.App.Identity, e.Previous.Identity); err != nil {
		return nil, err
	}
	if err := o.fence(); err != nil {
		return nil, err
	}
	if err := o.rename(client.EntryPrevious, client.EntryFailed, e.App.Identity); err != nil {
		return nil, err
	}
	if err := o.verify(client.EntryApp, o.request.Source); err != nil {
		return nil, err
	}
	if err := o.write("rolled_back"); err != nil {
		return nil, err
	}
	return &RollbackResult{Result: Result{Phase: o.phase}}, nil
}
