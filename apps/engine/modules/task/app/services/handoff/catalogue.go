package handoff

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type CatalogueQuery struct{ Caller capability.HandoffCaller }

// CatalogueResult names the granted project, or none.
type CatalogueResult struct{ Project *Project }

// Project is what the owner granted. Revision is empty when it cannot be read;
// Capabilities are none without Control.
type Project struct {
	ProjectID, WorkspaceID, Folder, Revision string
	Provider                                 task.Provider
	Model, Sandbox, ApprovalPolicy           string
	ExpiresAt                                time.Time
	See, Control                             bool
	Capabilities                             task.Capabilities
}

func (s *Service) Catalogue(ctx context.Context, q CatalogueQuery) (*CatalogueResult, error) {
	grant, err := s.enter(ctx, q.Caller)
	if err != nil {
		// No grant is an empty catalogue; a caller that may not ask is refused.
		if q.Caller == nil {
			return nil, err
		}
		if err := q.Caller(ctx); err != nil {
			return nil, err
		}
		return &CatalogueResult{}, nil
	}
	b := grant.Selection.Binding()
	revision, err := s.d.Revisions.Head(ctx, b.Writer)
	if err != nil {
		revision = ""
	}
	if err := s.disclose(ctx, q.Caller, grant); err != nil {
		return nil, err
	}
	return &CatalogueResult{Project: &Project{ProjectID: b.ProjectID, WorkspaceID: b.WorkspaceID, Folder: b.Writer.Path, Revision: revision,
		Provider: b.Provider, Model: b.Model, Sandbox: grant.Sandbox, ApprovalPolicy: grant.ApprovalPolicy, ExpiresAt: grant.ExpiresAt,
		See: grant.See, Control: grant.Control, Capabilities: controls(grant)}}, nil
}

// controls are the granted actions: none without the right to control.
func controls(grant *capability.HandoffGrant) task.Capabilities {
	if !grant.Control {
		return task.Capabilities{}
	}
	return grant.Capabilities
}
