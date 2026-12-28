package selftest

import (
	"context"

	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var listing = invocation.Call[wire.ComputerSelfTestHistoryRequest, *computerv1.SelfTestHistory]{
	Request: "ComputerSelfTestHistoryRequest", Response: "ComputerSelfTestHistory", Ended: ended[wire.ComputerSelfTestHistoryRequest],
}

// History lists the workspace's durable self-test parents, under the same
// refusals as MarkerHistory.
func (s *Server) History(ctx context.Context, in *computerv1.SelfTestHistoryRequest) (*computerv1.SelfTestHistory, error) {
	slot, err := s.selected(ctx)
	if err != nil {
		return nil, err
	}
	entries, err := slot.History(ctx, in.GetWorkspaceId())
	if err != nil {
		return nil, errUnavailable
	}
	result := &computerv1.SelfTestHistory{WorkspaceId: in.GetWorkspaceId(), Entries: make([]*computerv1.SelfTestHistoryEntry, 0, len(entries))}
	for _, entry := range entries {
		result.Entries = append(result.Entries, &computerv1.SelfTestHistoryEntry{Selection: selection(entry.Binding), Phase: text(string(entry.Phase))})
	}
	if !fits("ComputerSelfTestHistory", result) {
		return nil, errUnavailable
	}
	return result, nil
}
