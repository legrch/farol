package audit

import (
	"context"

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
	if s.desktop && in.GetClosing() {
		saved, drained, err := s.log.Drain(invocation.Connection(ctx), in.GetWriter(), in.GetDiagnostics())
		if err != nil {
			return nil, err
		}
		return &computerv1.OperationLogFlushResponse{Saved: saved, Drained: drained}, nil
	}
	saved, err := s.log.Flush(invocation.Connection(ctx), in.GetWriter(), in.GetDiagnostics())
	if err != nil {
		return nil, err
	}
	return &computerv1.OperationLogFlushResponse{Saved: saved, Drained: true}, nil
}
