package audit

import (
	"bytes"
	"context"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/audit"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var paging = invocation.Call[wire.OperationLogSnapshotRequest, *computerv1.OperationLogSnapshotResponse]{
	Request: "OperationLogSnapshotRequest", Response: "OperationLogSnapshotResponse", Ended: ended[wire.OperationLogSnapshotRequest],
}

// Snapshot answers one page of the retained log.
func (s *Server) Snapshot(ctx context.Context, in *computerv1.OperationLogSnapshotRequest) (*computerv1.OperationLogSnapshotResponse, error) {
	result, err := s.log.Snapshot(ctx, service.SnapshotQuery{Writer: in.GetWriter(), Known: in.GetKnown(), Cursor: in.GetCursor()})
	if err != nil {
		return nil, err
	}
	out := &computerv1.OperationLogSnapshotResponse{Revision: result.Revision, Names: result.Names, Unchanged: result.Unchanged,
		Entries:      append(append([]byte{'['}, bytes.Join(result.Entries, []byte{','})...), ']'),
		CorruptLines: uint32(result.Corrupt), ReadIncomplete: result.Incomplete}
	// Empty bytes are no JSON: a page without counts has no such member.
	if len(result.Counters) > 0 {
		out.Diagnostics = result.Counters
	}
	if result.Next != "" {
		out.Next = &result.Next
	}
	if result.Since != "" {
		out.Since = &result.Since
	}
	return out, nil
}
