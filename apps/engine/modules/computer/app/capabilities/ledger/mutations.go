package ledger

import "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"

// Mutations is the connector mutation view. A nil Capability has none.
func (r *Capability[M, P, S]) Mutations() (repo.Ledger[M], error) {
	if r == nil {
		return nil, errDependencies
	}
	return r.mutations, nil
}
