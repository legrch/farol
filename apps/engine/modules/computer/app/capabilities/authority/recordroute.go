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
func (s *Capability) RecordRoute(ctx context.Context, command RecordRouteCommand) (*RecordRouteResult, error) {
	route, err := document.Input("codexRoute", command.Route.Document())
	if err != nil {
		return &RecordRouteResult{Status: Refused, Code: codeInput}, nil
	}
	asked := document.New(document.Pair{Key: "kind", Value: "host.configure-codex-tasks"},
		document.Pair{Key: "workspaceId", Value: command.Route.WorkspaceID})
	made, err := s.route(ctx, asked, route, func(ctx context.Context) (connector.Recorded, error) {
		return s.deps.Records.SaveRoute(ctx, route, command.Route.Revision, route.Text("approvedAt")), nil
	})
	if err != nil {
		return nil, err
	}
	return &RecordRouteResult{Status: made.Status, Code: made.Code}, nil
}
