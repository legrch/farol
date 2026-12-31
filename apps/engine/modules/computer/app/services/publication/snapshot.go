package publication

import (
	"context"

	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
)

// SnapshotQuery reads the root state under the root state gate.
type SnapshotQuery struct{}

// SnapshotResult is a copy of the record, nil without one, and the root's
// uncertainty.
type SnapshotResult struct {
	Known   *rules.Known
	Unknown bool
}

// Snapshot copies the record and the uncertainty under R.
func (s *Service) Snapshot(_ context.Context, _ SnapshotQuery) (*SnapshotResult, error) {
	s.state.Lock()
	defer s.state.Unlock()
	return &SnapshotResult{Known: s.known.Clone(), Unknown: s.unknown}, nil
}
