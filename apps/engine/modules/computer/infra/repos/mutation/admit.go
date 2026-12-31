package mutation

import (
	"bytes"
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// Admit serializes comparison and publication under this one storage owner.
// Existing (including Prepared) is observation only. Changed payload/workspace
// is returned as Existing, letting the owning app classify its exact conflict.
func (r *Repo) Admit(ctx context.Context, state *mutation.State) (repo.MutationAdmission, error) {
	var out repo.MutationAdmission
	raw, err := encode(state)
	if err != nil {
		return out, err
	}
	if state.Phase() != mutation.Prepared {
		return out, failure("WORKSPACE_MUTATION_ADMISSION_NOT_PREPARED")
	}
	id := state.Binding().Identity
	key, err := recordKey(id)
	if err != nil {
		return out, err
	}
	if r == nil {
		return out, unavailable()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err = r.ready(ctx); err != nil {
		return out, err
	}
	existing, _, err := r.load(key, id)
	if err != nil {
		return out, err
	}
	if existing != nil {
		if err = r.ready(ctx); err != nil {
			return out, err
		}
		return repo.MutationAdmission{Status: repo.MutationExisting, Record: existing}, nil
	}
	if err = r.ready(ctx); err != nil {
		return out, err
	}
	err = r.disk.create(key, bytes.Clone(raw))
	if errors.Is(err, errExists) {
		// A racing publication is never this writer's fresh permit.
		existing, _, err = r.load(key, id)
		if err == nil && existing != nil && ctx.Err() == nil && r.disk.check() == nil {
			return repo.MutationAdmission{Status: repo.MutationExisting, Record: existing}, nil
		}
		// Even a nil-error missing observation cannot confirm this create.
		// Do not fall through to a later read that could mint a fresh permit.
		r.fenced = true
		return out, unknown()
	}
	if err != nil || ctx.Err() != nil || r.disk.check() != nil {
		r.fenced = true
		return out, unknown()
	}
	observed, observedRaw, err := r.load(key, id)
	if err != nil || observed == nil || !bytes.Equal(observedRaw, raw) || ctx.Err() != nil || r.disk.check() != nil {
		r.fenced = true
		return out, unknown()
	}
	return repo.MutationAdmission{Status: repo.MutationAdmitted, Record: observed}, nil
}
