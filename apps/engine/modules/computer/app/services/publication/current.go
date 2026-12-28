package publication

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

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

// Current is the root state one currentness check reads: the fence, the
// uncertainty and a copy of the record.
type Current struct {
	Revision          uint64
	Active, Exhausted bool
	// Withdrawing is a withdrawal under way: nothing is current beside it.
	Withdrawing bool
	Unknown     bool
	Known       *Known
}

// Fence is the fence the record was published at, and whether there is one.
func (k *Known) Fence() (string, bool) {
	if k == nil {
		return "", false
	}
	return k.Publication.Fence, true
}

// WithCurrentQuery runs Inspect over the current root state.
type WithCurrentQuery struct {
	Inspect func(Current) error
}

// WithCurrentResult reports an accepted inspection.
type WithCurrentResult struct{}

// WithCurrent holds F, then R, across Inspect, so a withdrawal, a poison and
// a republication wait for the check. Inspect performs no IO, takes no root
// gate and returns its own refusal, which WithCurrent returns unchanged.
func (s *Service) WithCurrent(_ context.Context, q WithCurrentQuery) (*WithCurrentResult, error) {
	if q.Inspect == nil {
		return nil, s.unavailable()
	}
	s.fence.Lock()
	defer s.fence.Unlock()
	s.state.Lock()
	defer s.state.Unlock()
	if err := q.Inspect(Current{Revision: s.revision, Active: s.active, Exhausted: s.exhausted, Withdrawing: s.withdrawing, Unknown: s.unknown, Known: s.knownCopy()}); err != nil {
		return nil, err
	}
	return &WithCurrentResult{}, nil
}

// HoldEffectsCommand runs one effect under the effects gate.
type HoldEffectsCommand struct {
	Run func() error
}

// HoldEffectsResult reports the effect's success.
type HoldEffectsResult struct{}

// HoldEffects serializes Run with publication, admission, renewal,
// retirement and continuity IO, and returns its error unchanged.
func (s *Service) HoldEffects(_ context.Context, cmd HoldEffectsCommand) (*HoldEffectsResult, error) {
	if cmd.Run == nil {
		return nil, s.unavailable()
	}
	s.effects.Lock()
	defer s.effects.Unlock()
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	return &HoldEffectsResult{}, nil
}

// IdentityQuery asks whom the root's publications belong to.
type IdentityQuery struct{}

// IdentityResult is the root's profile, backend generation, owner and
// computer.
type IdentityResult struct {
	Identity authority.PublicationIdentity
}

// Identity reads the identity this root was built for, from the root each time.
// It takes no gate: the identity is fixed for the root's life.
func (s *Service) Identity(_ context.Context, _ IdentityQuery) (*IdentityResult, error) {
	return &IdentityResult{Identity: s.identity()}, nil
}
