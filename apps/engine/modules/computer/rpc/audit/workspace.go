package audit

import (
	"context"
	"encoding/json"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/audit"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

// labels is the body of the wire. A contract cannot tell a list that is absent,
// which asks for the names, from an empty one, which forgets them all: told does.
type labels struct{ wire.OperationLogLabelsRequest }

// MarshalJSON is the body as the contract takes it.
func (l labels) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		wire.OperationLogLabelsRequest
		Told bool `json:"told"`
	}{l.OperationLogLabelsRequest, l.Workspaces != nil})
}

var labelling = invocation.Call[labels, *computerv1.OperationLogLabelsResponse]{
	Request: "OperationLogLabelsRequest", Response: "OperationLogLabelsResponse", Ended: ended[labels],
}

// Label takes the owner's workspace names from the desktop, and tells any peer
// the current ones.
func (s *Server) Label(ctx context.Context, in *computerv1.OperationLogLabelsRequest) (*computerv1.OperationLogLabelsResponse, error) {
	if in.GetTold() && !s.desktop {
		return nil, errRequest
	}
	command := service.LabelCommand{Set: in.GetTold()}
	for _, each := range in.GetWorkspaces() {
		command.Workspaces = append(command.Workspaces, service.Workspace{ID: each.GetId(), Label: each.GetLabel()})
	}
	result, err := s.log.Label(invocation.Connection(ctx), command)
	if err != nil {
		return nil, err
	}
	out := &computerv1.OperationLogLabelsResponse{Saved: result.Saved}
	for _, each := range result.Workspaces {
		out.Workspaces = append(out.Workspaces, &computerv1.OperationLogWorkspace{Id: each.ID, Label: each.Label})
	}
	return out, nil
}
