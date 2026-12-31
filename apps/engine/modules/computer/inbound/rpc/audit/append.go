package audit

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var appending = invocation.Call[wire.OperationLogAppendRequest, *computerv1.OperationLogAppendResponse]{
	Request: "OperationLogAppendRequest", Response: "OperationLogAppendResponse", Ended: ended[wire.OperationLogAppendRequest],
}

// Append makes a row of each event and stores it.
func (s *Server) Append(ctx context.Context, in *computerv1.OperationLogAppendRequest) (*computerv1.OperationLogAppendResponse, error) {
	command := service.AppendCommand{Writer: in.GetWriter(), Counters: in.GetDiagnostics(), Items: make([]audit.Item, len(in.GetEntries()))}
	for n, item := range in.GetEntries() {
		command.Items[n] = audit.Item{Event: item.GetEvent(), Workspace: item.WorkspaceId}
	}
	result, err := s.log.Append(invocation.Connection(ctx), command)
	if err != nil {
		return nil, err
	}
	return &computerv1.OperationLogAppendResponse{Entries: result.Entries, Saved: result.Saved}, nil
}
