package authority

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// RecordRouteCommand saves the route over the revision that its owner approved.
type RecordRouteCommand struct{ Route settings.TaskRoute }

// RecordRouteResult says what became of the write.
type RecordRouteResult struct {
	Status Status
	Code   string
}

// RecordRoute saves an approved Task route once, as a change of the owner.
func (s *Service) RecordRoute(ctx context.Context, command RecordRouteCommand) (*RecordRouteResult, error) {
	route, err := document.Input("codexRoute", command.Route.Document())
	if err != nil {
		return &RecordRouteResult{Status: Refused, Code: codeInput}, nil
	}
	asked := document.New(document.Pair{Key: "kind", Value: "host.configure-codex-tasks"},
		document.Pair{Key: "workspaceId", Value: command.Route.WorkspaceID})
	made, err := s.route(ctx, asked, route, func(ctx context.Context) (connector.Recorded, error) {
		return s.deps.Changes.SaveRoute(ctx, route, command.Route.Revision, route.Text("approvedAt"))
	})
	if err != nil {
		return nil, err
	}
	return &RecordRouteResult{Status: made.Status, Code: made.Code}, nil
}

// route changes the saved Task route. The Task brackets its own command, so it is
// not told as one of the owner's here; what it announces and saves is his.
func (s *Service) route(ctx context.Context, asked, route *document.Object, apply func(context.Context) (connector.Recorded, error)) (*ChangeResult, error) {
	writer := Writer{Authority: s, Apply: apply, Announce: s.deps.Changes.AnnouncedRoute(route)}
	return writer.byOwner().Change(ctx, ChangeCommand{Command: asked})
}
