package fence

import (
	"context"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

// Preserve preserves the markers of interrupted commands as history, for a fresh
// start that holds the lifetime alone, and says whether any shell command was
// ever interrupted here. No record is parsed, rewritten or removed, and a
// half-done archive is finished by the next one.
//
// The same start reclaims an empty mutation directory: with the lifetime and
// the admission both held alone, every process that could have made it is gone.
func (s *Capability) Preserve(ctx context.Context) (bool, error) {
	entries, err := s.files.ListEntries()
	if err != nil {
		return false, fence.Refused(err)
	}
	held, err := s.files.HasMutationLock()
	if err != nil {
		return false, fence.Refused(err)
	}
	if !entries.Present && !held {
		return false, nil
	}
	lock, err := s.exclusive(ctx, domain.ErrFenceBusy)
	if err != nil {
		return false, err
	}
	interrupted, err := false, fence.Refused(s.files.ReclaimMutationLock())
	if err == nil && entries.Present {
		interrupted, err = s.archive()
	}
	if err = released(err, lock); err != nil {
		return false, err
	}
	return interrupted, nil
}

// archive runs with the admission held alone.
func (s *Capability) archive() (bool, error) {
	entries, err := s.files.ListEntries()
	if err != nil {
		return false, fence.Refused(err)
	}
	found, moved := false, false
	for _, name := range entries.Names {
		interrupted, renamed, err := s.preserve(name)
		if err != nil {
			return false, changed(err, moved)
		}
		found = found || interrupted
		moved = moved || renamed
	}
	return found, nil
}

func (s *Capability) preserve(name string) (interrupted, moved bool, err error) {
	move, interrupted, err := fence.Archive(name)
	if err != nil || !interrupted {
		return false, false, err
	}
	if err := s.files.CheckEntry(name); err != nil {
		return false, false, err
	}
	if !move {
		return true, false, nil
	}
	taken, err := s.files.HasEntry(fence.History(name))
	if err != nil {
		return false, false, err
	}
	if taken {
		return false, false, domain.ErrFenceShell
	}
	if err := s.files.RenameEntry(repoport.RenameEntryParams{
		From: name,
		To:   fence.History(name),
	}); err != nil {
		return false, false, err
	}
	if err := s.files.SyncEntries(); err != nil {
		return false, true, fence.Doubtful(err)
	}
	return true, true, nil
}
