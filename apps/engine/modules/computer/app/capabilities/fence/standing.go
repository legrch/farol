package fence

import (
	"context"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

// Standing says whether a record of a summary phase is on disk, readable or
// not. It reads the names alone. A directory that cannot be listed answers
// nothing.
func (s *Capability) Standing(context.Context) (bool, error) {
	entries, err := s.files.ListEntries()
	if err != nil {
		return false, domain.ErrFenceUnread
	}
	return slices.ContainsFunc(entries.Names, fence.Recorded), nil
}
