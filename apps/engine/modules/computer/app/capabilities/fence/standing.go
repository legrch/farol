package fence

import (
	"context"
	"slices"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

// Standing says whether a record of a summary phase is on disk, readable or
// not. It reads the names alone. A directory that cannot be listed answers
// nothing.
func (s *Capability) Standing(context.Context) (bool, error) {
	names, _, err := s.files.Entries()
	if err != nil {
		return false, domain.ErrUnread
	}
	return slices.ContainsFunc(names, domain.Recorded), nil
}
