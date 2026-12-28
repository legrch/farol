package audit

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/audit"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var flushing = invocation.Call[wire.OperationLogFlushRequest, *computerv1.OperationLogFlushResponse]{
	Request: "OperationLogFlushRequest", Response: "OperationLogFlushResponse", Ended: ended[wire.OperationLogFlushRequest],
}

// Flush stores a writer's last counts. The desktop's closing one drains the log;
// an attached process that closes ends nothing of the core.
func (s *Server) Flush(ctx context.Context, in *computerv1.OperationLogFlushRequest) (*computerv1.OperationLogFlushResponse, error) {
	command := service.FlushCommand{Writer: in.GetWriter(), Counters: in.GetDiagnostics()}
	if s.desktop && in.GetClosing() {
		result, err := s.log.Drain(invocation.Connection(ctx), command)
		if err != nil {
			return nil, err
		}
		return &computerv1.OperationLogFlushResponse{Saved: result.Saved, Drained: result.Drained}, nil
	}
	result, err := s.log.Flush(invocation.Connection(ctx), command)
	if err != nil {
		return nil, err
	}
	return &computerv1.OperationLogFlushResponse{Saved: result.Saved, Drained: true}, nil
}
