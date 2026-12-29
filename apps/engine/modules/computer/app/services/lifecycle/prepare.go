package lifecycle

import (
	"context"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

type PrepareCommand struct {
	Digest string
	Seen   Revision
}

type PrepareResult struct{}

// Prepare admits the members of one new launch contract and revokes every other
// one. One asked under an older revision is refused. A Stop that arrives while
// it runs wins: admission stays closed and this contract is never admitted.
func (s *Service) Prepare(ctx context.Context, cmd PrepareCommand) (*PrepareResult, error) {
	if !domain.Digest(cmd.Digest) {
		return nil, domain.ErrDigest
	}
	err := error(domain.ErrStopped)
	if cmd.Seen.Lifetime == s.id {
		s.with(func(state *domain.State) { err = state.Prepare(cmd.Seen.Stop) })
	}
	if err != nil {
		return nil, err
	}
	superseded := func() (stopped bool) {
		s.with(func(state *domain.State) { stopped = state.Superseded(cmd.Seen.Stop) })
		return stopped
	}
	lock, err := s.files.Lock(ctx, true, patience)
	if err != nil {
		return nil, domain.Refused(err)
	}
	wrote := false
	if err = s.prepare(cmd.Digest, superseded, &wrote); err != nil {
		err = outcome(err, wrote)
	}
	if err = released(err, lock); err != nil {
		return nil, err
	}
	return &PrepareResult{}, nil
}

// prepare runs with the lifetime held alone. A preparation that a Stop overtook
// before it wrote anything writes nothing: a newer one may be waiting its turn.
// One overtaken while it wrote takes back what it published.
func (s *Service) prepare(digest string, superseded func() bool, wrote *bool) error {
	if superseded() {
		return domain.ErrStopped
	}
	for _, step := range []func() error{s.settled, s.inactive, s.clean} {
		if err := step(); err != nil {
			return err
		}
	}
	if superseded() {
		return domain.ErrStopped
	}
	err := s.publish(digest, wrote)
	if !superseded() {
		return err
	}
	// Still alone: close admission and revoke, including what was just
	// published.
	created, failed := s.files.Mark(domain.Stopping)
	*wrote = *wrote || created
	if failed == nil {
		failed = s.revoke(wrote)
	}
	if failed != nil {
		return failed
	}
	return domain.ErrStopped
}

func (s *Service) publish(digest string, wrote *bool) error {
	s.with((*domain.State).Publish)
	if err := s.revoke(wrote); err != nil {
		return err
	}
	created, err := s.files.Mark(domain.Prepared(digest))
	*wrote = *wrote || created
	if err != nil {
		return err
	}
	revoked, err := s.files.Marker(domain.Revoked(digest))
	if err != nil {
		return err
	}
	if revoked {
		return domain.ErrReused
	}
	stopping, err := s.files.Marker(domain.Stopping)
	if err != nil {
		return err
	}
	if stopping {
		if err := s.files.Resume(); err != nil {
			return err
		}
		*wrote = true
	}
	return s.files.Sync()
}
