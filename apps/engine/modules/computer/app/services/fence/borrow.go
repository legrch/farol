package fence

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Borrowed is this owner as the lifetime's fresh start borrows it.
type Borrowed struct{ s *Service }

var _ capability.ShellHistory = Borrowed{}

// Borrow lends the owner's shell history.
func Borrow(s *Service) Borrowed { return Borrowed{s: s} }

// Preserve is Service.Archive.
func (b Borrowed) Preserve(ctx context.Context) (bool, error) {
	result, err := b.s.Archive(ctx, ArchiveCommand{})
	if err != nil {
		return false, err
	}
	return result.Interrupted, nil
}
