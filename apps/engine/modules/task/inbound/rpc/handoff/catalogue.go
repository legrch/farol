package handoff

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	wire "github.com/legrch/farol/gen/desktop/v1"
	taskv1 "github.com/legrch/farol/gen/task/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var cataloguing = invocation.Call[wire.Empty, *taskv1.HandoffCatalogue]{
	Request: "Empty", Response: "TaskHandoffCatalogue", Ended: ended[wire.Empty],
}

// Catalogue answers the project of the grant.
func (s *Server) Catalogue(ctx context.Context, _ *taskv1.HandoffCatalogueRequest) (*taskv1.HandoffCatalogue, error) {
	found, err := s.tasks.Catalogue(budget.Ending(ctx, invocation.Ending(ctx)), handoffsvc.CatalogueQuery{})
	if err != nil {
		return nil, err
	}
	return catalogue(found), nil
}

func catalogue(r *handoffsvc.CatalogueResult) *taskv1.HandoffCatalogue {
	p := r.Project
	if p == nil {
		return &taskv1.HandoffCatalogue{Reason: optional(r.Reason)}
	}
	return &taskv1.HandoffCatalogue{Projects: []*taskv1.HandoffProject{{
		ProjectId: p.ProjectID, WorkspaceId: p.WorkspaceID, Folder: text(p.Folder), Revision: optional(p.Revision),
		Provider: string(p.Provider), Model: text(p.Model), Sandbox: p.Sandbox, ApprovalPolicy: p.ApprovalPolicy,
		ExpiresAt: p.ExpiresAt.UTC().Format(time.RFC3339Nano), See: p.See, Control: p.Control, Capabilities: capabilities(p.Capabilities),
	}}}
}
