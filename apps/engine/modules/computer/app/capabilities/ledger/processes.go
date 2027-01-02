package ledger

import repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"

// Processes is the connector process view. A nil Capability has none.
func (r *Capability[M, P]) Processes() (repoport.Ledger[P], error) {
	if r == nil {
		return nil, errDependencies
	}
	return r.processes, nil
}
