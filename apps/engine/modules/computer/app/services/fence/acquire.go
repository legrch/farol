package fence

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

type AcquireCommand struct {
	// GiveWay, where set, says that the call only reads. It is called with the
	// reason when someone takes the fence alone, and the call has to end then.
	GiveWay func(why error)
}

// AcquireResult holds the fence open for one Computer effect: no phase can be
// raised until the lock is released.
type AcquireResult struct{ Lock repo.FenceLock }

// Acquire refuses with the code the tool answers: a phase is active, or the
// fence cannot be read.
func (s *Service) Acquire(ctx context.Context, command AcquireCommand) (*AcquireResult, error) {
	if command.GiveWay == nil {
		return s.acquire(ctx)
	}
	joined, err := s.join(ctx, command.GiveWay)
	if err != nil {
		return nil, err
	}
	admitted, err := s.acquire(ctx)
	if err != nil {
		s.leave(joined)
		return nil, err
	}
	admitted.Lock = read{admitted.Lock, func() { s.leave(joined) }}
	return admitted, nil
}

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

func (s *Service) acquire(ctx context.Context) (*AcquireResult, error) {
	lock, busy, err := s.files.Admission(ctx, false)
	switch {
	case err != nil:
		return nil, domain.ErrUnread
	case busy:
		return nil, s.holder()
	}
	if err := s.admit(); err != nil {
		// A refusal whose own admission stays held is no plain refusal.
		if failed := lock.Release(); failed != nil {
			return nil, errors.Join(domain.ErrRelease, err, failed)
		}
		return nil, err
	}
	return &AcquireResult{Lock: lock}, nil
}

// holder is the refusal of an admission while another holds the fence alone.
func (s *Service) holder() error {
	s.turn <- struct{}{}
	defer func() { <-s.turn }()
	if s.draining {
		return domain.ErrDraining
	}
	return domain.ErrActive
}
