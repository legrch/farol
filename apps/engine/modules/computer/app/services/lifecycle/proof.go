package lifecycle

import (
	"context"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

type ProofQuery struct{}

// ProofResult is the current revision of this owner, and the acknowledgement of
// its newest Stop if it has one: a marker, a restart or an older Stop cannot
// make one.
type ProofResult struct {
	Revision Revision
	Proof    *Proof
}

// Proof only observes: it reads no marker, and neither stops nor confirms
// again.
func (s *Service) Proof(context.Context, ProofQuery) (*ProofResult, error) {
	var result ProofResult
	s.with(func(state *domain.State) { result = s.proof(state) })
	return &result, nil
}
