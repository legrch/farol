package inspection

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/inspection"
)

type InspectInterruptedQuery struct {
	Root      inspection.MutationRoot
	Selection inspection.MutationSelection
	Expected  []inspection.SettledRecord
	Visit     func(inspection.InterruptedInspection) error
}

type InspectInterruptedResult struct{}

func (s *Service) InspectInterrupted(ctx context.Context, q InspectInterruptedQuery) (*InspectInterruptedResult, error) {
	if !s.available() {
		return nil, ErrUnavailable
	}
	if err := s.mutation.InspectInterrupted(ctx, q.Root, q.Selection, q.Expected, q.Visit); err != nil {
		return nil, err
	}
	return &InspectInterruptedResult{}, nil
}
