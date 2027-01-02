package mutation

import (
	"bytes"
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/document"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/fault"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// AdmitMutation serializes comparison and publication under this one storage owner.
// Existing (including Prepared) is observation only. Changed payload/workspace
// is returned as Existing, letting the owning app classify its exact conflict.
func (r *Repo) AdmitMutation(ctx context.Context, state *mutation.State) (repoport.MutationAdmission, error) {
	var out repoport.MutationAdmission
	raw, err := document.Encode(state)
	if err != nil {
		return out, err
	}
	if state.Phase() != mutation.Prepared {
		return out, fault.NewFailure("WORKSPACE_MUTATION_ADMISSION_NOT_PREPARED")
	}
	id := state.Binding().Identity
	key, err := document.RecordKey(id)
	if err != nil {
		return out, err
	}
	if r == nil {
		return out, fault.Unavailable()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err = r.ready(ctx); err != nil {
		return out, err
	}
	existing, err := r.existingEdit(key, id)
	if err != nil {
		return out, err
	}
	if err = r.ready(ctx); err != nil {
		return out, err
	}
	if existing.Status != "" {
		return existing, nil
	}
	err = r.disk.Create(key, bytes.Clone(raw))
	if errors.Is(err, fault.ErrExists) {
		// A racing publication is never this writer's fresh permit.
		existing, err = r.existingEdit(key, id)
		if err == nil && existing.Status != "" && ctx.Err() == nil && r.disk.Check() == nil {
			return existing, nil
		}
		// Even a nil-error missing observation cannot confirm this create.
		// Do not fall through to a later read that could mint a fresh permit.
		r.fenced = true
		return out, fault.Unknown()
	}
	if err != nil || ctx.Err() != nil || r.disk.Check() != nil {
		r.fenced = true
		return out, fault.Unknown()
	}
	observed, observedRaw, err := r.load(key, id)
	if err != nil || observed == nil || !bytes.Equal(observedRaw, raw) || ctx.Err() != nil || r.disk.Check() != nil {
		r.fenced = true
		return out, fault.Unknown()
	}
	return repoport.MutationAdmission{
		Status: repoport.MutationAdmitted,
		Record: observed,
	}, nil
}

// A command holds the same connector key as an edit. Only a complete record
// under this exact identity proves that this attempt could not have written.
func (r *Repo) existingEdit(key string, id mutation.Identity) (repoport.MutationAdmission, error) {
	state, raw, err := r.load(key, id)
	if err != nil && id.Scope == mutation.ScopeConnector && raw != nil && commandClient(raw, id).Valid() {
		return repoport.MutationAdmission{Status: repoport.MutationHeld}, nil
	}
	if state == nil || err != nil {
		return repoport.MutationAdmission{}, err
	}
	return repoport.MutationAdmission{
		Status: repoport.MutationExisting,
		Record: state,
	}, nil
}
