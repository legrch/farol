package selection

import (
	"context"

	app "github.com/legrch/farol/apps/engine/modules/task/app/services/selection"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
	taskv1 "github.com/legrch/farol/gen/task/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

var reading = invocation.Call[wire.TaskSelectedCodexReadRequest, *taskv1.SelectedCodexReadResponse]{
	Request: "TaskSelectedCodexReadRequest", Response: "TaskSelectedCodexReadResponse",
	// Nothing was read for a caller that left before.
	Ended: func(*wire.TaskSelectedCodexReadRequest) error { return task.ErrUnavailable },
}

// Read answers what the selected turn came to.
func (s *Server) Read(ctx context.Context, in *taskv1.SelectedCodexReadRequest) (*taskv1.SelectedCodexReadResponse, error) {
	result, err := s.slot.Read(ctx, app.ReadQuery{IncludeResult: in.GetIncludeResult()})
	if err != nil {
		return nil, err
	}
	out := result.Thread
	return &taskv1.SelectedCodexReadResponse{Selection: contracted(named(s.slot.Published())), Lifecycle: text(string(out.Lifecycle)), Text: text(out.Text),
		Source: text(out.Source), Snapshot: text(out.Snapshot), Retained: out.Retained, ResultEvidence: text(out.ResultEvidence)}, nil
}

// judged refuses a request that is not one of this read as Task's own invalid
// input, before it can take a lease.
func judged(served invocation.Served) invocation.Served {
	return func(method rpc.Method) envelope.Method {
		out := served(method)
		admitted := out.Handle
		out.Handle = func(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
			if _, err := reading.Admit(request); err != nil || ctx == nil || request.OperationID != "" {
				return refusal(task.ErrInvalid)
			}
			return admitted(ctx, request)
		}
		return out
	}
}
