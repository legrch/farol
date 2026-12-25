package fence

import (
	"context"
	"errors"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

type ReserveCommand struct{ OperationID string }

type ReserveResult struct{}

// Reserve marks a shell command durably, under an acquired admission and before
// its dispatch. From here a crash leaves its outcome unknown, and only this
// owner may still work beside the marker.
func (s *Service) Reserve(_ context.Context, cmd ReserveCommand) (*ReserveResult, error) {
	if !domain.Reservable(cmd.OperationID) {
		return nil, domain.ErrShellID
	}
	name := domain.Shell(cmd.OperationID)
	if err := s.files.Reserve(name, cmd.OperationID); err != nil {
		return nil, domain.Refused(err)
	}
	s.keep(name, true)
	return &ReserveResult{}, nil
}

type ClearCommand struct{ OperationID string }

type ClearResult struct{}

// Clear removes the marker of a command this owner reserved and proved over.
func (s *Service) Clear(_ context.Context, cmd ClearCommand) (*ClearResult, error) {
	name := domain.Shell(cmd.OperationID)
	if !s.owns(name) {
		return nil, domain.ErrOwner
	}
	removed, err := s.files.Remove(name)
	if err != nil {
		return nil, changed(err, removed)
	}
	if !removed {
		return nil, domain.ErrOwner
	}
	if err := s.files.Sync(); err != nil {
		return nil, domain.Doubtful(err)
	}
	s.keep(name, false)
	return &ClearResult{}, nil
}

type QuarantineCommand struct{ OperationID string }

type QuarantineResult struct{}

// Quarantine gives a marker up without removing it: the end of its command is
// not proven, so it fences this owner too.
func (s *Service) Quarantine(_ context.Context, cmd QuarantineCommand) (*QuarantineResult, error) {
	s.keep(domain.Shell(cmd.OperationID), false)
	return &QuarantineResult{}, nil
}

type ArchiveCommand struct{}

// ArchiveResult says whether any shell command was ever interrupted here.
type ArchiveResult struct{ Interrupted bool }

// Archive preserves the markers of interrupted commands as history, for a fresh
// start that holds the lifetime alone. No record is parsed, rewritten or
// removed, and a half-done archive is finished by the next one.
//
// The same start reclaims an empty mutation directory: with the lifetime and
// the admission both held alone, every process that could have made it is gone.
func (s *Service) Archive(ctx context.Context, _ ArchiveCommand) (*ArchiveResult, error) {
	_, present, err := s.files.Entries()
	if err != nil {
		return nil, domain.Refused(err)
	}
	held, err := s.files.Held()
	if err != nil {
		return nil, domain.Refused(err)
	}
	if !present && !held {
		return &ArchiveResult{}, nil
	}
	lock, err := s.exclusive(ctx, domain.ErrBusy)
	if err != nil {
		return nil, err
	}
	interrupted, err := false, domain.Refused(s.files.Reclaim())
	if err == nil && present {
		interrupted, err = s.archive()
	}
	if err = released(err, lock); err != nil {
		return nil, err
	}
	return &ArchiveResult{Interrupted: interrupted}, nil
}

// archive runs with the admission held alone.
func (s *Service) archive() (bool, error) {
	names, _, err := s.files.Entries()
	if err != nil {
		return false, domain.Refused(err)
	}
	found, moved := false, false
	for _, name := range names {
		interrupted, renamed, err := s.preserve(name)
		if err != nil {
			return false, changed(err, moved)
		}
		found = found || interrupted
		moved = moved || renamed
	}
	return found, nil
}

func (s *Service) preserve(name string) (interrupted, moved bool, err error) {
	move, interrupted, err := domain.Archive(name)
	if err != nil || !interrupted {
		return false, false, err
	}
	if err := s.files.Private(name); err != nil {
		return false, false, err
	}
	if !move {
		return true, false, nil
	}
	taken, err := s.files.Exists(domain.History(name))
	if err != nil {
		return false, false, err
	}
	if taken {
		return false, false, domain.ErrShell
	}
	if err := s.files.Rename(name, domain.History(name)); err != nil {
		return false, false, err
	}
	if err := s.files.Sync(); err != nil {
		return false, true, domain.Doubtful(err)
	}
	return true, true, nil
}

type DrainCommand struct{}

// DrainResult holds every Computer tool and every raise out until the lock is
// released.
type DrainResult struct{ Lock *Hold }

// Hold is both exclusions of a drain.
type Hold struct{ release func() error }

func (h *Hold) Release() error { return h.release() }

// Drain takes the fence alone for work that replaces the product. It waits for
// no effect: busy or unreadable is refused, and only a call that reads is ended
// for it.
func (s *Service) Drain(ctx context.Context, _ DrainCommand) (*DrainResult, error) {
	mutation, err := s.files.Mutation(ctx, 0)
	if err != nil {
		return nil, domain.Refused(err)
	}
	// Said before the fence is taken, so that nobody it refuses reads another
	// reason.
	s.drains(true)
	lock, err := s.exclusive(ctx, domain.ErrDraining)
	if err != nil {
		s.drains(false)
		return nil, errors.Join(err, mutation.Release())
	}
	release := func() error {
		err := lock.Release()
		s.drains(false)
		return errors.Join(err, mutation.Release())
	}
	if err := s.admit(); err != nil {
		return nil, errors.Join(err, release())
	}
	return &DrainResult{Lock: &Hold{release: release}}, nil
}
