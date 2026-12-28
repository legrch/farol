package selftest

import (
	"context"

	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var beginning = invocation.Call[wire.ComputerSelfTestStart, *computerv1.SelfTestObserve]{
	Request: "ComputerSelfTestStart", Response: "ComputerSelfTestObserve", Ended: ended[wire.ComputerSelfTestStart],
}

// MarkerBegin selects the operation's original durable parent and admits
// its marker once. A refused selection is refused; a store without markers
// is unavailable; a marker not admitted now is unknown, never retried.
func (s *Server) MarkerBegin(ctx context.Context, in *computerv1.SelfTestStart) (*computerv1.SelfTestObserve, error) {
	slot, err := s.selected(ctx)
	if err != nil {
		return nil, err
	}
	execution, err := slot.Select(ctx, in.GetWorkspaceId(), invocation.Operation(ctx), publication(in.GetPublication()))
	if err != nil {
		return nil, errRefused
	}
	markers := slot.MarkerRepository()
	if markers == nil {
		return nil, errUnavailable
	}
	if !execution.AdmitMarker(ctx, markers) {
		return nil, errMarker
	}
	return reserved(ctx, in, execution)
}
