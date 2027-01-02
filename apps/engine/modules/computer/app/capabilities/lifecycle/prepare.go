package lifecycle

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

// Prepare admits the members of one new launch contract and revokes every other
// one. One asked under an older revision is refused. A Stop that arrives while
// it runs wins: admission stays closed and this contract is never admitted.
func (s *Capability) Prepare(ctx context.Context, params capabilityport.LifecyclePrepareParams) error {
	digest := params.Digest
	seen := params.Seen

	if !lifecycle.Digest(digest) {
		return domain.ErrLifecycleDigest
	}
	err := error(domain.ErrLifecycleStopped)
	if seen.Lifetime == s.id {
		s.with(func(state *lifecycle.State) { err = state.Prepare(seen.Stop) })
	}
	if err != nil {
		return err
	}
	superseded := func() (stopped bool) {
		s.with(func(state *lifecycle.State) { stopped = state.Superseded(seen.Stop) })
		return stopped
	}
	lock, err := s.files.LockLifetime(ctx, repoport.LockLifetimeParams{
		Exclusive: true,
		Wait:      patience,
	})
	if err != nil {
		return lifecycle.Refused(err)
	}
	wrote := false
	if err = s.prepare(digest, superseded, &wrote); err != nil {
		err = outcome(err, wrote)
	}
	if err = released(err, lock); err != nil {
		return err
	}
	return nil
}

// prepare runs with the lifetime held alone. A preparation that a Stop overtook
// before it wrote anything writes nothing: a newer one may be waiting its turn.
// One overtaken while it wrote takes back what it published.
func (s *Capability) prepare(digest string, superseded func() bool, wrote *bool) error {
	if superseded() {
		return domain.ErrLifecycleStopped
	}
	for _, step := range []func() error{s.settled, s.inactive, s.clean} {
		if err := step(); err != nil {
			return err
		}
	}
	if superseded() {
		return domain.ErrLifecycleStopped
	}
	err := s.publish(digest, wrote)
	if !superseded() {
		return err
	}
	// Still alone: close admission and revoke, including what was just
	// published.
	created, failed := s.files.CreateMarker(lifecycle.Stopping)
	*wrote = *wrote || created
	if failed == nil {
		failed = s.revoke(wrote)
	}
	if failed != nil {
		return failed
	}
	return domain.ErrLifecycleStopped
}

func (s *Capability) publish(digest string, wrote *bool) error {
	s.with((*lifecycle.State).Publish)
	if err := s.revoke(wrote); err != nil {
		return err
	}
	created, err := s.files.CreateMarker(lifecycle.Prepared(digest))
	*wrote = *wrote || created
	if err != nil {
		return err
	}
	revoked, err := s.files.HasMarker(lifecycle.Revoked(digest))
	if err != nil {
		return err
	}
	if revoked {
		return domain.ErrLifecycleReused
	}
	stopping, err := s.files.HasMarker(lifecycle.Stopping)
	if err != nil {
		return err
	}
	if stopping {
		if err := s.files.DeleteStoppingMarker(); err != nil {
			return err
		}
		*wrote = true
	}
	return s.files.SyncDirectory()
}
