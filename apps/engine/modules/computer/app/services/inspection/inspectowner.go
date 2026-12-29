package inspection

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/inspection"
)

type InspectOwnerQuery struct {
	Root      inspection.MutationRoot
	Selection inspection.MutationSelection
	Expected  []inspection.OwnerRecord
	Visit     func(inspection.OwnerInspection) error
}

type InspectOwnerResult struct{}

func (s *Service) InspectOwner(ctx context.Context, q InspectOwnerQuery) (*InspectOwnerResult, error) {
	if !s.available() {
		return nil, ErrUnavailable
	}
	if err := s.mutation.InspectOwner(ctx, q.Root, q.Selection, q.Expected, q.Visit); err != nil {
		return nil, err
	}
	return &InspectOwnerResult{}, nil
}
