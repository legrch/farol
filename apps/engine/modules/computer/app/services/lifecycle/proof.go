package lifecycle

import (
	"context"
	"time"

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

// Proof names the owner's lifetime and the Stop and preparation it proved.
type Proof struct {
	Lifetime          string
	Stop, Preparation int
}

func (s *Service) proof(state *domain.State) ProofResult {
	result := ProofResult{Revision: Revision{Lifetime: s.id, Stop: state.Stops()}}
	if confirmed, ok := state.Proof(); ok {
		result.Proof = &Proof{Lifetime: s.id, Stop: confirmed.Stop, Preparation: confirmed.Preparation}
	}
	return result
}

// proven runs a check of a standing Stop with every member excluded: the
// exclusive lock is the proof that none lives.
func (s *Service) proven(ctx context.Context, wait time.Duration, current func() error) (err error) {
	if wait <= 0 {
		wait = patience
	}
	lock, err := s.files.Lock(ctx, true, wait)
	if err != nil {
		return domain.Refused(err)
	}
	wrote := false
	defer func() { err = released(err, lock) }()
	steps := []func() error{s.settled, s.marked}
	if current != nil {
		// A confirmation also revokes, unless something newer arrived during
		// the wait.
		steps = append(steps, current, func() error { return s.revoke(&wrote) })
	}
	for _, step := range append(steps, s.inactive, s.clean) {
		if err := step(); err != nil {
			return outcome(err, wrote)
		}
	}
	return nil
}
