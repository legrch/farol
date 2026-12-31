package handoff

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type CatalogueQuery struct{}

// CatalogueResult names the granted project, or none. Reason is the code of why
// there is none, and empty beside a project.
type CatalogueResult struct {
	Project *Project
	Reason  string
}

func (call oneCall) Catalogue(ctx context.Context, _ CatalogueQuery) (*CatalogueResult, error) {
	s := call.s
	grant, err := s.d.Access.Enter(ctx, call.by)
	if err != nil {
		// No grant is an empty catalogue; a caller that may not ask is refused.
		if call.by.Caller == nil {
			return nil, err
		}
		if err := call.by.Caller(ctx); err != nil {
			return nil, err
		}
		return &CatalogueResult{Reason: task.ErrUnsupported.Error()}, nil
	}
	b := grant.Selection.Binding()
	revision, err := s.d.Revisions.Head(ctx, b.Writer)
	if err != nil {
		revision = ""
	}
	if err := s.d.Access.Disclose(ctx, call.by, grant); err != nil {
		return nil, err
	}
	available := grant.Capabilities.Granted(grant.Control)
	if revision == "" {
		available.Create = false
	}
	return &CatalogueResult{Project: &Project{ProjectID: b.ProjectID, WorkspaceID: b.WorkspaceID, Folder: b.Writer.Path, Revision: revision,
		Provider: b.Provider, Model: b.Model, Sandbox: grant.Sandbox, ApprovalPolicy: grant.ApprovalPolicy, ExpiresAt: grant.ExpiresAt,
		See: grant.See, Control: grant.Control, Capabilities: available}}, nil
}

func (c *Connector) Catalogue(ctx context.Context, q CatalogueQuery) (*CatalogueResult, error) {
	return seen(ctx, c, func(ctx context.Context, calls calls) (*CatalogueResult, error) {
		return calls.Catalogue(ctx, q)
	})
}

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
