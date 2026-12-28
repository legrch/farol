package selftest

import (
	"context"

	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var listingMarkers = invocation.Call[wire.ComputerSelfTestHistoryRequest, *computerv1.SelfTestMarkerHistory]{
	Request: "ComputerSelfTestHistoryRequest", Response: "ComputerSelfTestMarkerHistory", Ended: ended[wire.ComputerSelfTestHistoryRequest],
}

// MarkerHistory lists the workspace's self-test markers. A missing slot, a
// refused listing or a result outside the wire schema is unavailable.
func (s *Server) MarkerHistory(ctx context.Context, in *computerv1.SelfTestHistoryRequest) (*computerv1.SelfTestMarkerHistory, error) {
	slot, err := s.selected(ctx)
	if err != nil {
		return nil, err
	}
	entries, err := slot.Markers(ctx, in.GetWorkspaceId())
	if err != nil {
		return nil, errUnavailable
	}
	result := &computerv1.SelfTestMarkerHistory{WorkspaceId: in.GetWorkspaceId(), Entries: make([]*computerv1.SelfTestMarkerEntry, 0, len(entries))}
	for _, entry := range entries {
		result.Entries = append(result.Entries, &computerv1.SelfTestMarkerEntry{Selection: selection(entry.Binding), Phase: text(string(entry.Phase))})
	}
	if !fits("ComputerSelfTestMarkerHistory", result) {
		return nil, errUnavailable
	}
	return result, nil
}
