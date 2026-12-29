package inspection

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/inspection"
)

type InspectAccessQuery struct {
	Root     string
	Binding  inspection.AccessBinding
	Expected [32]byte
	Visit    func(inspection.AccessInspection) error
}

type InspectAccessResult struct{}

func (s *Service) InspectAccess(ctx context.Context, q InspectAccessQuery) (*InspectAccessResult, error) {
	if !s.available() {
		return nil, ErrUnavailable
	}
	if err := s.access.InspectAccess(ctx, q.Root, q.Binding, q.Expected, q.Visit); err != nil {
		return nil, err
	}
	return &InspectAccessResult{}, nil
}
