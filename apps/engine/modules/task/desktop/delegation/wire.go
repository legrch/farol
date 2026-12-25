package delegation

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/task/contracts/thread"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
)

var errResponseInvalid = errors.New("task_response_invalid")

// Methods binds one already selected Task/turn facade. Root owns selection and
// lifetime; these bodies cannot supply an Owner, route, epoch, model or grant.
// This is not NativeRuntime registration or native provider qualification.
func (g *Ingress) Methods() map[string]envelope.Method {
	if g == nil {
		return nil
	}
	methods := make(map[string]envelope.Method)
	add := func(name, shape string, handle func(context.Context, envelope.Request) (*envelope.Outcome, error)) {
		methods[name] = envelope.Method{Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
			if wire.RequiresOperationID(name) != (r.OperationID != "") || ipc.ValidateJSON(r.Body) != nil || wire.Validate(shape, r.Body) != nil {
				return envelope.InvalidRequest()
			}
			return handle(ctx, r)
		}}
	}
	add("task.resolve", "Empty", func(ctx context.Context, _ envelope.Request) (*envelope.Outcome, error) {
		value, err := g.Resolve(ctx)
		if err != nil {
			return wireFailure(err)
		}
		return WireOutcome("TaskResolution", wireResolution(value))
	})
	add("task.create", "TaskCreate", func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		var in wire.TaskCreate
		if json.Unmarshal(r.Body, &in) != nil {
			return envelope.InvalidRequest()
		}
		value, err := g.Create(ctx, r.OperationID, CreateRequest{Message: in.Message})
		if err != nil {
			return wireFailure(err)
		}
		return wireMutation(value)
	})
	add("task.continue", "TaskContinue", func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		var in wire.TaskContinue
		if json.Unmarshal(r.Body, &in) != nil {
			return envelope.InvalidRequest()
		}
		value, err := g.Continue(ctx, r.OperationID, ContinueRequest{DispatchID: in.DispatchId, Message: in.Message})
		if err != nil {
			return wireFailure(err)
		}
		return wireMutation(value)
	})
	add("task.resume", "TaskResume", func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		var in wire.TaskResume
		if json.Unmarshal(r.Body, &in) != nil {
			return envelope.InvalidRequest()
		}
		value, err := g.Resume(ctx, r.OperationID, ResumeRequest{DispatchID: in.DispatchId, Message: in.Message})
		if err != nil {
			return wireFailure(err)
		}
		return wireMutation(value)
	})
	add("task.message", "TaskMessage", func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		var in wire.TaskMessage
		if json.Unmarshal(r.Body, &in) != nil {
			return envelope.InvalidRequest()
		}
		value, err := g.Message(ctx, r.OperationID, MessageRequest{DispatchID: in.DispatchId, Message: in.Message})
		if err != nil {
			return wireFailure(err)
		}
		return wireMutation(value)
	})
	// Explicit provider observation is a read: it cannot issue a new provider turn.
	// Its selected owner may retain observed state; unknown never becomes dispatch.
	add("task.observe", "Empty", func(ctx context.Context, _ envelope.Request) (*envelope.Outcome, error) {
		value, err := g.Observe(ctx)
		if err != nil {
			return wireFailure(err)
		}
		return WireOutcome("TaskStatus", wireStatus(value))
	})
	for _, name := range []string{"task.status", "task.result"} {
		add(name, "TaskDispatchRequest", func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
			var in wire.TaskDispatchRequest
			if json.Unmarshal(r.Body, &in) != nil {
				return envelope.InvalidRequest()
			}
			var value *DispatchResponse
			var err error
			if name == "task.result" {
				value, err = g.Result(ctx, DispatchRequest{DispatchID: in.DispatchId})
			} else {
				value, err = g.Status(ctx, DispatchRequest{DispatchID: in.DispatchId})
			}
			if err != nil {
				return wireFailure(err)
			}
			return WireOutcome("TaskDispatch", wireDispatch(value))
		})
	}
	add("task.operation.status", "TaskOperationRequest", func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		var in wire.TaskOperationRequest
		if json.Unmarshal(r.Body, &in) != nil {
			return envelope.InvalidRequest()
		}
		value, err := g.Operation(ctx, OperationRequest{OperationID: in.OperationId})
		if err != nil {
			return wireFailure(err)
		}
		return WireOutcome("TaskOperation", wireOperation(value))
	})
	add("task.observation.read", "TaskObservationRequest", func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		var in wire.TaskObservationRequest
		if json.Unmarshal(r.Body, &in) != nil {
			return envelope.InvalidRequest()
		}
		req := ObservationRequest{DispatchID: in.DispatchId}
		if in.Cursor != nil {
			req.Cursor = Cursor{StreamID: in.Cursor.StreamId, Generation: envelope.Uint(in.Cursor.Generation), Sequence: envelope.Uint(in.Cursor.Sequence)}
		}
		if in.Limit != nil {
			req.Limit = int(*in.Limit)
		}
		if in.IncludeResult != nil {
			req.IncludeResult = *in.IncludeResult
		}
		value, err := g.Observation(ctx, req)
		if err != nil {
			return wireFailure(err)
		}
		return WireOutcome("TaskObservation", wireObservation(value))
	})
	return methods
}

func wireFailure(err error) (*envelope.Outcome, error) {
	var failure *Failure
	if !errors.As(err, &failure) {
		return nil, err
	}
	code := failure.Code
	if len(code) == 0 || len(code) > 128 {
		code = "TASK_OUTCOME_UNKNOWN"
	}
	for _, r := range code {
		if !(r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_') {
			code = "TASK_OUTCOME_UNKNOWN"
			break
		}
	}
	status := "unknown"
	switch code {
	case "TASK_INPUT_INVALID", "TASK_IDENTITY_MISMATCH", "TASK_NOT_FOUND", "TASK_OPERATION_CONFLICT", "TASK_PROJECT_BUSY", "TASK_STATE_REFUSED", "TASK_RUNTIME_INPUT_INVALID", "TASK_RUNTIME_IDENTITY_MISMATCH":
		status = "refused"
	case "TASK_UNAVAILABLE", "TASK_CAPABILITY_UNAVAILABLE", "TASK_RUNTIME_UNAVAILABLE", "TASK_RUNTIME_OWNER_UNAVAILABLE", "TASK_RUNTIME_AUTHORITY_UNAVAILABLE", "TASK_RUNTIME_CODEX_ADAPTER_UNAVAILABLE", "TASK_RUNTIME_CLAUDE_SELECTION_UNAVAILABLE", "TASK_RUNTIME_COMPUTER_PROCESS_UNAVAILABLE", "TASK_RUNTIME_CLAUDE_HOST_UNAVAILABLE", "TASK_RUNTIME_RESERVATION_UNAVAILABLE", "TASK_RUNTIME_PROVIDER_UNAVAILABLE", "TASK_RUNTIME_CAPABILITY_UNAVAILABLE":
		status = "unavailable"
	}
	// Cancellation can follow a possible effect. It does not establish refusal.
	return &envelope.Outcome{Status: status, Code: code}, nil
}

// SelectedOutcome answers a failed selected Codex read. It carries no data.
func SelectedOutcome(err error) (*envelope.Outcome, error) {
	code := thread.Classify(err).Code
	status := "unknown"
	switch code {
	case "TASK_INPUT_INVALID", "TASK_IDENTITY_MISMATCH", "TASK_STATE_REFUSED":
		status = "refused"
	case "TASK_UNAVAILABLE":
		status = "unavailable"
	case "TASK_REQUEST_CANCELLED", "TASK_OBSERVATION_UNKNOWN":
	default:
		code = "TASK_OBSERVATION_UNKNOWN"
	}
	return &envelope.Outcome{Status: status, Code: code}, nil
}

func WireOutcome(shape string, value any) (*envelope.Outcome, error) {
	raw, err := json.Marshal(value)
	if err != nil || ipc.ValidateJSON(raw) != nil || wire.Validate(shape, raw) != nil {
		return nil, errResponseInvalid
	}
	return &envelope.Outcome{Status: "ok", Data: raw}, nil
}
