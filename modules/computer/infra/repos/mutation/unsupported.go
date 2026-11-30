//go:build !darwin

package mutation

import "context"

func openNative(Root) (storage, error) {
	return nil, failure("WORKSPACE_MUTATION_STORE_UNSUPPORTED")
}

// Retain is unavailable off Darwin: there is no clone, swap or flush primitive.
func (r *Repository) Retain(context.Context, RetainOptions) <-chan RetainResult {
	out := make(chan RetainResult, 1)
	out <- RetainResult{Gate: "unsupported"}
	close(out)
	return out
}
