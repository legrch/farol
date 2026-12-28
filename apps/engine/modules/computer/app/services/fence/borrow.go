package fence

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

// Borrowed is this owner as the lifetime borrows it: its fresh start the shell
// history, and the members of the lifetime the admission of each call.
type Borrowed struct{ s *Service }

var (
	_ capability.ShellHistory   = Borrowed{}
	_ capability.ExecutionFence = Borrowed{}
)

// Borrow lends the owner's shell history and its admission.
func Borrow(s *Service) Borrowed { return Borrowed{s: s} }

// Preserve is Service.Archive.
func (b Borrowed) Preserve(ctx context.Context) (bool, error) {
	result, err := b.s.Archive(ctx, ArchiveCommand{})
	if err != nil {
		return false, err
	}
	return result.Interrupted, nil
}

// Admit is Service.Acquire.
func (b Borrowed) Admit(ctx context.Context, giveWay func(why error)) (repo.FenceLock, error) {
	result, err := b.s.Acquire(ctx, AcquireCommand{GiveWay: giveWay})
	if err != nil {
		return nil, err
	}
	return result.Lock, nil
}
