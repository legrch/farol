package audit

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/audit"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var noticing = invocation.Call[wire.OperationLogInterruptedRequest, *computerv1.OperationLogInterruptedResponse]{
	Request: "OperationLogInterruptedRequest", Response: "OperationLogInterruptedResponse", Ended: ended[wire.OperationLogInterruptedRequest],
}

// Notice writes the notice of each command an earlier run left under way.
func (s *Server) Notice(ctx context.Context, _ *computerv1.OperationLogInterruptedRequest) (*computerv1.OperationLogInterruptedResponse, error) {
	result, err := s.log.Notice(invocation.Connection(ctx), service.NoticeCommand{})
	if err != nil {
		return nil, err
	}
	return &computerv1.OperationLogInterruptedResponse{Recorded: result.Recorded}, nil
}
