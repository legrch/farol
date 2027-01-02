package audit

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var appending = invocation.Call[wire.OperationLogAppendRequest, *computer.OperationLogAppendResponse]{
	Response: "OperationLogAppendResponse",
}

// Append makes a row of each event and stores it.
func (s *Server) Append(ctx context.Context, in *computer.OperationLogAppendRequest) (*computer.OperationLogAppendResponse, error) {
	slot := attached(ctx)
	items := make([]audit.Item, len(in.GetEntries()))
	for n, item := range in.GetEntries() {
		items[n] = audit.Item{
			Event:     item.GetEvent(),
			Workspace: item.WorkspaceId,
		}
		if !s.desktop {
			items[n].Client = &slot.client
		}
	}
	entries, saved, err := s.log.Append(invocation.Connection(ctx), in.GetWriter(), items, in.GetDiagnostics())
	if err != nil {
		return nil, err
	}
	return &computer.OperationLogAppendResponse{
		Entries: entries,
		Saved:   saved,
	}, nil
}
