package fence

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

func (s *Service) owns(name string) bool {
	s.turn <- struct{}{}
	defer func() { <-s.turn }()
	return s.owned[name]
}

// admit judges the directory. A directory that cannot be listed fences.
func (s *Service) admit() error {
	names, _, err := s.files.Entries()
	if err != nil {
		return domain.ErrUnread
	}
	return domain.Admit(names, s.owns, func(name string) domain.Entry {
		_, entry := s.files.Inspect(name)
		return entry
	})
}

func (s *Service) acquire(ctx context.Context) (repo.FenceLock, error) {
	lock, busy, err := s.files.Admission(ctx, false)
	switch {
	case err != nil:
		return nil, domain.ErrUnread
	case busy:
		return nil, domain.ErrActive
	}
	if err := s.admit(); err != nil {
		// A refusal whose own admission stays held is no plain refusal.
		if failed := lock.Release(); failed != nil {
			return nil, errors.Join(domain.ErrRelease, err, failed)
		}
		return nil, err
	}
	return lock, nil
}
