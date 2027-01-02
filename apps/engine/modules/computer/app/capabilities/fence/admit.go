package fence

import (
	"context"
	"errors"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

// Admit lends the lock until the member finishes its call. A reader must
// stay registered until it gives the lock back, even if release fails.
func (s *Capability) Admit(ctx context.Context, giveWay func(why error)) (repoport.FenceLock, error) {
	if giveWay == nil {
		return s.acquire(ctx)
	}
	joined, err := s.join(ctx, giveWay)
	if err != nil {
		return nil, err
	}
	lock, err := s.acquire(ctx)
	if err != nil {
		s.leave(joined)
		return nil, err
	}
	return read{lock, func() { s.leave(joined) }}, nil
}

// read is the lock of one reader's admission.
type read struct {
	repoport.FenceLock
	leave func()
}

func (l read) Release() error {
	err := l.FenceLock.Release()
	l.leave()
	return err
}

// admit judges the directory. A directory that cannot be listed fences.
func (s *Capability) admit() error {
	entries, err := s.files.ListEntries()
	if err != nil {
		return domain.ErrFenceUnread
	}
	return fence.Admit(entries.Names, func(name string) fence.Entry {
		inspection := s.files.InspectEntry(name)
		return inspection.Entry
	})
}

func (s *Capability) acquire(ctx context.Context) (repoport.FenceLock, error) {
	admission, err := s.files.LockAdmission(ctx, false)
	switch {
	case err != nil:
		return nil, domain.ErrFenceUnread
	case admission.Busy:
		return nil, domain.ErrFenceActive
	}
	if err := s.admit(); err != nil {
		// A refusal whose own admission stays held is no plain refusal.
		if failed := admission.Lock.Release(); failed != nil {
			return nil, errors.Join(domain.ErrFenceRelease, err, failed)
		}
		return nil, err
	}
	return admission.Lock, nil
}
