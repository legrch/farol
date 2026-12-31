package mutation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

func (r *Repo) load(key string, id mutation.Identity) (*mutation.State, []byte, error) {
	raw, err := r.disk.read(key)
	if err != nil {
		return nil, nil, unavailable()
	}
	if raw == nil {
		return nil, nil, nil
	}
	state, err := decode(raw)
	if err != nil {
		return nil, nil, err
	}
	if state.Binding().Identity != id {
		return nil, nil, failure("WORKSPACE_MUTATION_BINDING_MISMATCH")
	}
	return state, raw, nil
}

// Load neither admits, writes, syncs, creates directories nor removes staging.
// A fenced writer cannot label visible but unconfirmed publication "durable".
func (r *Repo) Load(ctx context.Context, id mutation.Identity) (*mutation.State, error) {
	key, err := recordKey(id)
	if err != nil {
		return nil, err
	}
	if r == nil {
		return nil, unavailable()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err = r.ready(ctx); err != nil {
		return nil, err
	}
	state, _, err := r.load(key, id)
	if err != nil {
		return nil, err
	}
	if err = r.ready(ctx); err != nil {
		return nil, err
	}
	return state, nil
}
