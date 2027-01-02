package mutation

import (
	"bytes"
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// SaveMutation preserves the TS store's exact no-op and prepared-to-terminal rule.
// One failed publication attempt fences the whole writer; no Save is retried.
func (r *Repo) SaveMutation(ctx context.Context, state *mutation.State) error {
	state, err := durable(state)
	if err != nil {
		return err
	}
	raw, err := encode(state)
	if err != nil {
		return err
	}
	id := state.Binding().Identity
	key, err := recordKey(id)
	if err != nil {
		return err
	}
	if r == nil {
		return unavailable()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err = r.ready(ctx); err != nil {
		return err
	}
	existing, previous, err := r.load(key, id)
	if err != nil {
		return err
	}
	if existing == nil {
		return failure("WORKSPACE_MUTATION_STATE_MISSING")
	}
	// A retired record under this key is never rewritten.
	if existing.Binding() != state.Binding() || bytes.HasPrefix(previous, scratchEnvelope) {
		return failure("WORKSPACE_MUTATION_BINDING_MISMATCH")
	}
	if _, err = existing.Apply(*state); err != nil {
		return failure("WORKSPACE_MUTATION_TERMINAL_IMMUTABLE")
	}
	if bytes.Equal(raw, previous) {
		return r.ready(ctx)
	}
	if err = r.ready(ctx); err != nil {
		return err
	}
	if err = r.disk.replace(key, bytes.Clone(raw), bytes.Clone(previous)); err != nil || ctx.Err() != nil || r.disk.check() != nil {
		r.fenced = true
		return unknown()
	}
	observed, err := r.disk.read(key)
	if err != nil || !bytes.Equal(raw, observed) || ctx.Err() != nil || r.disk.check() != nil {
		r.fenced = true
		return unknown()
	}
	return nil
}
