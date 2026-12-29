package inspection

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/inspection"
)

type InspectEmptyQuery struct{ Root inspection.MutationRoot }

type InspectEmptyResult struct{ Inspection inspection.EmptyInspection }

func (s *Service) InspectEmpty(ctx context.Context, q InspectEmptyQuery) (*InspectEmptyResult, error) {
	if !s.available() {
		return nil, ErrUnavailable
	}
	v, err := s.mutation.InspectEmpty(ctx, q.Root)
	if err != nil {
		return nil, err
	}
	if v == nil {
		return nil, ErrUnavailable
	}
	return &InspectEmptyResult{Inspection: *v}, nil
}
