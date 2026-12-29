package authority

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// ClearRouteCommand forgets the saved Task route.
type ClearRouteCommand struct{}

// ClearRouteResult says what became of the write.
type ClearRouteResult struct {
	Status Status
	Code   string
}

// ClearRoute forgets the route. Where there is none it still moves the revision.
func (s *Service) ClearRoute(ctx context.Context, _ ClearRouteCommand) (*ClearRouteResult, error) {
	asked := document.New(document.Pair{Key: "kind", Value: "host.clear-codex-tasks"})
	made, err := s.route(ctx, asked, nil, s.deps.Changes.ForgetRoute)
	if err != nil {
		return nil, err
	}
	return &ClearRouteResult{Status: made.Status, Code: made.Code}, nil
}
