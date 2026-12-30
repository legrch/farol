package ledger

import "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"

// Stages is the self-test scratch view. A nil Capability has none.
func (r *Capability[M, P, S]) Stages() (repo.Ledger[S], error) {
	if r == nil {
		return nil, errDependencies
	}
	return r.stages, nil
}
