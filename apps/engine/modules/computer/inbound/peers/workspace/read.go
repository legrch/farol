package workspace

import (
	"context"

	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

type ReadRequest struct {
	OwnerID, SessionID, TaskID        string
	TaskEpoch                         uint64
	ParticipantID, TurnID             string
	Generation                        uint64
	CallID, WorkspaceID, RelativePath string
}
type ReadResponse struct {
	TaskID, TurnID                    string
	CallID, WorkspaceID, RelativePath string
	Text                              string
	Bytes                             uint64
}

// Read reads one whole file. Who reads is the binding of the service's lease.
func (c *Contract) Read(ctx context.Context, request ReadRequest) (*ReadResponse, error) {
	out, err := c.service.Read(ctx, workspacesvc.ReadQuery{WorkspaceID: request.WorkspaceID, RelativePath: request.RelativePath})
	if err != nil {
		return nil, workspace.Disclosed(err)
	}
	if out == nil {
		return nil, workspace.Disclosed(nil)
	}
	return &ReadResponse{TaskID: request.TaskID, TurnID: request.TurnID, CallID: request.CallID, WorkspaceID: request.WorkspaceID,
		RelativePath: request.RelativePath, Text: out.Text, Bytes: out.Bytes}, nil
}
