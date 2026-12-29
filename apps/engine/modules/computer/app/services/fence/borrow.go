package fence

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

// Borrow lends the owner's shell history and its admission.
func Borrow(s *Service) Borrowed { return Borrowed{s: s} }

// Borrowed is this owner as the lifetime borrows it: its fresh start the shell
// history, and the members of the lifetime the admission of each call.
type Borrowed struct{ s *Service }

var (
	_ capability.ShellHistory   = Borrowed{}
	_ capability.ExecutionFence = Borrowed{}
)

// Preserve is Service.Archive.
func (b Borrowed) Preserve(ctx context.Context) (bool, error) {
	result, err := b.s.Archive(ctx, ArchiveCommand{})
	if err != nil {
		return false, err
	}
	return result.Interrupted, nil
}

// Admit lends the lock until the member finishes its call. A reader must
// stay registered until it gives the lock back, even if release fails.
func (b Borrowed) Admit(ctx context.Context, giveWay func(why error)) (repo.FenceLock, error) {
	if giveWay == nil {
		return b.s.acquire(ctx)
	}
	joined, err := b.s.join(ctx, giveWay)
	if err != nil {
		return nil, err
	}
	lock, err := b.s.acquire(ctx)
	if err != nil {
		b.s.leave(joined)
		return nil, err
	}
	return read{lock, func() { b.s.leave(joined) }}, nil
}
