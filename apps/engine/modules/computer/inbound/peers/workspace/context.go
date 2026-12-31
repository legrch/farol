package workspace

import (
	"context"

	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// Context is an owning in-process contract. Core owns any future wire mapping;
// no roots or approvals are admitted from these correlation fields.
type ContextRequest struct {
	OwnerID, SessionID, TaskID        string
	TaskEpoch                         uint64
	ParticipantID, TurnID             string
	Generation                        uint64
	CallID, WorkspaceID, RelativePath string
}
type Root struct{ Path, Device, Inode string }
type ContextResponse struct {
	OwnerID, SessionID, TaskID        string
	TaskEpoch                         uint64
	ParticipantID, TurnID             string
	Generation                        uint64
	CallID, WorkspaceID, RelativePath string
	Root                              string
	ApprovedRoot                      Root
	Scope                             string
	// WritableByOthers marks a root that group or other users can write to.
	WritableByOthers bool
}

func (c *Contract) Context(ctx context.Context, request ContextRequest) (*ContextResponse, error) {
	return c.directoryContext(ctx, request, false)
}

func (c *Contract) Inspect(ctx context.Context, request ContextRequest) (*ContextResponse, error) {
	return c.directoryContext(ctx, request, true)
}

func (c *Contract) directoryContext(ctx context.Context, request ContextRequest, inspectOnly bool) (*ContextResponse, error) {
	read := c.app().Context
	if inspectOnly {
		read = func(ctx context.Context, q workspacesvc.ContextQuery) (*workspacesvc.ContextResult, error) {
			result, err := c.app().Inspect(ctx, workspacesvc.InspectQuery(q))
			return (*workspacesvc.ContextResult)(result), err
		}
	}
	out, err := read(ctx, workspacesvc.ContextQuery{OwnerID: request.OwnerID, SessionID: request.SessionID, TaskID: request.TaskID, TaskEpoch: request.TaskEpoch,
		ParticipantID: request.ParticipantID, TurnID: request.TurnID, Generation: request.Generation, CallID: request.CallID, WorkspaceID: request.WorkspaceID, RelativePath: request.RelativePath})
	if err != nil {
		return nil, workspace.Disclosed(err)
	}
	if out == nil {
		return nil, workspace.Disclosed(nil)
	}
	return &ContextResponse{OwnerID: out.OwnerID, SessionID: out.SessionID, TaskID: out.TaskID, TaskEpoch: out.TaskEpoch, ParticipantID: out.ParticipantID, TurnID: out.TurnID,
		Generation: out.Generation, CallID: out.CallID, WorkspaceID: out.WorkspaceID, RelativePath: out.RelativePath, Root: out.Root,
		ApprovedRoot: Root{Path: out.ApprovedRoot.Path, Device: out.ApprovedRoot.Device, Inode: out.ApprovedRoot.Inode}, Scope: out.Scope, WritableByOthers: out.WritableByOthers}, nil
}
