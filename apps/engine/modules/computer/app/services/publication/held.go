package publication

import (
	"context"

	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
)

// HeldQuery names the gates the caller holds: Fence (F), State (R) and
// Effects (E). Known asks for a copy of the record; it needs State.
type HeldQuery struct {
	Fence, State, Effects bool
	Known                 bool
}

// HeldResult is the root state read under the held gates: Revision, Active
// and Exhausted under F, Unknown and Known under R and Retiring under E. A
// field whose gate the query does not name is zero. Known is a copy.
type HeldResult struct {
	Revision          uint64
	Active, Exhausted bool
	Unknown           bool
	Known             *rules.Known
	Retiring          bool
}

// Held reads the root state for a caller that already holds the named
// gates, as the borrowers of the root's gates do until their state moves
// (P10c to P10f). It takes no gate, reads only the fields those gates guard
// and never fails.
func (s *Service) Held(_ context.Context, q HeldQuery) (*HeldResult, error) {
	var out HeldResult
	if q.Fence {
		out.Revision, out.Active, out.Exhausted = s.activation.Revision, s.activation.Active, s.activation.Exhausted
	}
	if q.State {
		out.Unknown = s.unknown
		if q.Known {
			out.Known = s.known.Clone()
		}
	}
	if q.Effects {
		out.Retiring = s.retiring
	}
	return &out, nil
}
