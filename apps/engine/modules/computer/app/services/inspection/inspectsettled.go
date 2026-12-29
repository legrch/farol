package inspection

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/inspection"
)

type InspectSettledQuery struct {
	Root      inspection.MutationRoot
	Selection inspection.MutationSelection
	Expected  []inspection.SettledRecord
	Visit     func(inspection.SettledInspection) error
}

type InspectSettledResult struct{}

func (s *Service) InspectSettled(ctx context.Context, q InspectSettledQuery) (*InspectSettledResult, error) {
	if !s.available() {
		return nil, ErrUnavailable
	}
	if err := s.mutation.InspectSettled(ctx, q.Root, q.Selection, q.Expected, q.Visit); err != nil {
		return nil, err
	}
	return &InspectSettledResult{}, nil
}
