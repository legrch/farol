package publication

import "context"

// SnapshotQuery reads the root state under the root state gate.
type SnapshotQuery struct{}

// SnapshotResult is a copy of the record, nil without one, and the root's
// uncertainty.
type SnapshotResult struct {
	Known   *Known
	Unknown bool
}

// Snapshot copies the record and the uncertainty under R.
func (s *Service) Snapshot(_ context.Context, _ SnapshotQuery) (*SnapshotResult, error) {
	s.state.Lock()
	defer s.state.Unlock()
	return &SnapshotResult{Known: s.knownCopy(), Unknown: s.unknown}, nil
}
