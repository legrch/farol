package inspection

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/inspection"
)

type InspectClosedEmptyQuery struct {
	Root  inspection.MutationRoot
	Visit func(inspection.EmptyInspection) error
}

type InspectClosedEmptyResult struct{}

func (s *Service) InspectClosedEmpty(ctx context.Context, q InspectClosedEmptyQuery) (*InspectClosedEmptyResult, error) {
	if !s.available() {
		return nil, ErrUnavailable
	}
	if err := s.mutation.InspectClosedEmpty(ctx, q.Root, q.Visit); err != nil {
		return nil, err
	}
	return &InspectClosedEmptyResult{}, nil
}
