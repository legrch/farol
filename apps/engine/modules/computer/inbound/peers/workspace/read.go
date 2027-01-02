package workspace

import (
	"context"
	"errors"

	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

type ReadRequest struct {
	OwnerID       string
	SessionID     string
	TaskID        string
	TaskEpoch     uint64
	ParticipantID string
	TurnID        string
	Generation    uint64
	CallID        string
	WorkspaceID   string
	RelativePath  string
}
type ReadResponse struct {
	TaskID       string
	TurnID       string
	CallID       string
	WorkspaceID  string
	RelativePath string
	Text         string
	Bytes        uint64
}

// Read reads one whole file. Who reads is the binding of the service's lease.
func (c *Server) Read(ctx context.Context, request ReadRequest) (*ReadResponse, error) {
	expected := authority.Binding{
		Identity: authority.Identity{
			OwnerID:   request.OwnerID,
			SessionID: request.SessionID,
			TaskID:    request.TaskID,
			TaskEpoch: request.TaskEpoch,
		},
		ParticipantID: request.ParticipantID,
		TurnID:        request.TurnID,
	}
	out, err := c.service.ReadFile(ctx, workspacesvc.ReadFileQuery{
		Expected:     expected,
		WorkspaceID:  request.WorkspaceID,
		RelativePath: request.RelativePath,
	})
	if err != nil {
		var admission *workspacesvc.AdmissionError
		var decided *domain.WorkspaceFailure
		switch {
		case errors.As(err, &decided):
			return nil, published(err)
		case errors.As(err, &admission):
			return nil, admission.Cause
		default:
			return nil, published(workspace.Disclosed(err))
		}
	}
	if out == nil {
		return nil, published(workspace.Disclosed(nil))
	}
	return &ReadResponse{
		TaskID:       request.TaskID,
		TurnID:       request.TurnID,
		CallID:       request.CallID,
		WorkspaceID:  request.WorkspaceID,
		RelativePath: request.RelativePath,
		Text:         out.Text,
		Bytes:        out.Bytes,
	}, nil
}

// published is a refusal as the module publishes it to a neighbor. Any other
// error stays itself.
func published(err error) error {
	var decided *domain.WorkspaceFailure
	if !errors.As(err, &decided) || decided == nil {
		return err
	}
	return &Failure{
		Code:     decided.Code,
		Source:   decided.Source,
		Retry:    decided.Retry,
		Excluded: decided.Excluded,
	}
}
