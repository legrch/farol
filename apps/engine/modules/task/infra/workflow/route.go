package workflow

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	wf "github.com/legrch/farol/apps/engine/modules/task/domain/workflow"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
)

// Controls reads the published control facades a lifetime retains as opaque
// values.
type Controls struct{}

var _ capability.WorkflowControls = Controls{}

func (Controls) Facade(retained any) bool {
	c, ok := retained.(*control.Contract)
	return ok && c != nil
}

func (Controls) Resolve(ctx context.Context, retained any, in capability.WorkflowSelection) (*task.Binding, any, error) {
	c, ok := retained.(*control.Contract)
	if !ok || c == nil {
		return nil, nil, wf.ErrWorkflowIdentity
	}
	out, err := c.Resolve(ctx, control.ResolveRequest{Selection: selection(in)})
	if err != nil || out == nil {
		return nil, nil, err
	}
	b := answered(out.Binding)
	return &b, out, nil
}

// answered is the domain form of the binding a facade answered for.
func answered(b control.Binding) task.Binding {
	root := func(in control.Root) task.Root {
		return task.Root{Path: in.Path, Device: in.Device, Inode: in.Inode, GitCommonDirectory: in.GitCommonDirectory}
	}
	return task.Binding{Provider: task.Provider(b.Provider), ProfileID: b.ProfileID, HostID: b.HostID, ProjectID: b.ProjectID, WorkspaceID: b.WorkspaceID, Project: root(b.Project), Writer: root(b.Writer), ModelAlias: b.ModelAlias, Model: b.Model, Effort: b.Effort, ConfigDigest: b.ConfigDigest}
}

// routed serves Routes from a captured workflow's opaque routes.
type routed struct{ routes capability.WorkflowRoutes }

func (r routed) Selected(ctx context.Context, taskID string) (*control.Contract, error) {
	return facade(r.routes.Selected(ctx, taskID))
}

func (r routed) Original(ctx context.Context, taskID, operationID string) (*control.Contract, error) {
	return facade(r.routes.Original(ctx, taskID, operationID))
}

func (r routed) Resolve(ctx context.Context, in capability.WorkflowSelection) (*control.ResolveResponse, error) {
	answer, err := r.routes.Resolve(ctx, in)
	if err != nil {
		return nil, err
	}
	out, ok := answer.(*control.ResolveResponse)
	if !ok {
		return nil, wf.ErrWorkflowIdentity
	}
	return out, nil
}

func facade(retained any, err error) (*control.Contract, error) {
	if err != nil {
		return nil, err
	}
	c, ok := retained.(*control.Contract)
	if !ok {
		return nil, wf.ErrWorkflowIdentity
	}
	return c, nil
}
