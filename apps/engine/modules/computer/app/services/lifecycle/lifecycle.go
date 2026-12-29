// Package lifecycle is the owner of the Computer MCP lifetime under one launch
// root: it prepares a launch contract, admits the processes that serve it,
// closes admission for a Stop and says when that Stop is proven.
//
// One Service is one owner. What it confirmed is known only to it: another one
// reads the same markers and answers unconfirmed.
package lifecycle

import (
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

func (s *Service) with(change func(*domain.State)) {
	s.turn <- struct{}{}
	defer func() { <-s.turn }()
	change(&s.state)
}

// outcome makes a failure unknown once a marker may have changed.
func outcome(err error, wrote bool) error {
	if wrote {
		return domain.Doubtful(err)
	}
	return domain.Refused(err)
}

// released reports a lock that could not be given up.
func released(err error, lock repo.LifetimeLock) error {
	if failed := lock.Release(); failed != nil {
		return domain.Doubtful(failed)
	}
	return err
}

// inactive holds that every member marker is whole. It is asked under the
// exclusive lock, which excludes every living member: what is left is history.
func (s *Service) inactive() error {
	entries, err := s.files.Entries()
	if err != nil {
		return err
	}
	members, err := domain.Members(entries)
	if err != nil {
		return err
	}
	for _, name := range members {
		there, err := s.files.Marker(name)
		if err != nil {
			return err
		}
		if !there {
			return domain.ErrMarker
		}
	}
	return nil
}

func (s *Service) settled() error {
	entries, err := s.files.Entries()
	if err != nil {
		return err
	}
	return domain.Settled(entries)
}

func (s *Service) clean() error {
	fenced, err := s.files.Fenced()
	if err != nil {
		return err
	}
	return domain.Clean(fenced)
}

// revoke ends every prepared contract. It runs with the lifetime held alone.
// wrote is set once a revocation was made.
func (s *Service) revoke(wrote *bool) error {
	entries, err := s.files.Entries()
	if err != nil {
		return err
	}
	return domain.Revocations(entries, func(prepared, revoked string) error {
		if _, err := s.files.Revocable(prepared); err != nil {
			return err
		}
		created, err := s.files.Mark(revoked)
		*wrote = *wrote || created
		return err
	})
}

// marked holds that a Stop closed admission.
func (s *Service) marked() error {
	there, err := s.files.Marker(domain.Stopping)
	if err == nil && !there {
		err = domain.ErrStop
	}
	return err
}

func (s *Service) leave(member *Member, unresolved bool) error {
	if !unresolved {
		if err := s.files.Unmark(member.marker); err != nil {
			return domain.Refused(err)
		}
	}
	if err := s.files.Sync(); err != nil {
		return domain.Doubtful(err)
	}
	return released(nil, member.lock)
}
