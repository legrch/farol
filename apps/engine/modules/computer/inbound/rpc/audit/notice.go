package audit

import (
	"context"

	"github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var noticing = invocation.Call[wire.OperationLogInterruptedRequest, *computer.OperationLogInterruptedResponse]{
	Response: "OperationLogInterruptedResponse",
}

// Notice writes the notice of each command an earlier run left under way.
func (s *Server) Notice(ctx context.Context, _ *computer.OperationLogInterruptedRequest) (*computer.OperationLogInterruptedResponse, error) {
	recorded, err := s.log.Notice(invocation.Connection(ctx))
	if err != nil {
		return nil, err
	}
	return &computer.OperationLogInterruptedResponse{Recorded: recorded}, nil
}
