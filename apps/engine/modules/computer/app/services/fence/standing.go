package fence

import (
	"context"
	"slices"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

type StandingQuery struct{}

// StandingResult says whether a record of a summary phase is on disk, readable
// or not.
type StandingResult struct{ Recorded bool }

// Standing reads the names alone. A directory that cannot be listed answers
// nothing.
func (s *Service) Standing(_ context.Context, _ StandingQuery) (*StandingResult, error) {
	names, _, err := s.files.Entries()
	if err != nil {
		return nil, domain.ErrUnread
	}
	return &StandingResult{Recorded: slices.ContainsFunc(names, domain.Recorded)}, nil
}
