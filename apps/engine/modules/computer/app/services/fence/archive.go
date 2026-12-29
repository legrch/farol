package fence

import (
	"context"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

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
