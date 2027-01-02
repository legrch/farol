package audit

import (
	"context"

	"github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var flushing = invocation.Call[wire.OperationLogFlushRequest, *computer.OperationLogFlushResponse]{
	Response: "OperationLogFlushResponse",
}

// Flush stores a writer's last counts. The desktop's closing one drains the log;
// an attached process that closes ends nothing of the core.
func (s *Server) Flush(ctx context.Context, in *computer.OperationLogFlushRequest) (*computer.OperationLogFlushResponse, error) {
	if s.desktop && in.GetClosing() {
		saved, drained, err := s.log.Drain(invocation.Connection(ctx), in.GetWriter(), in.GetDiagnostics())
		if err != nil {
			return nil, err
		}
		return &computer.OperationLogFlushResponse{
			Saved:   saved,
			Drained: drained,
		}, nil
	}
	saved, err := s.log.Flush(invocation.Connection(ctx), in.GetWriter(), in.GetDiagnostics())
	if err != nil {
		return nil, err
	}
	return &computer.OperationLogFlushResponse{
		Saved:   saved,
		Drained: true,
	}, nil
}
