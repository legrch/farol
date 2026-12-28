// Package handoff is the connector ingress of the handoff operations and of the
// owner's own: the methods, their shapes and what an answer says. Who may ask,
// and when, is the run's in the handoff service.
package handoff

import (
	"context"
	"encoding/json"

	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
)

// Tasks are the handoff operations of one connector slot.
type Tasks interface {
	Catalogue(context.Context, handoffsvc.CatalogueQuery) (*handoffsvc.CatalogueResult, error)
	List(context.Context, handoffsvc.ListQuery) (*handoffsvc.ListResult, error)
	Status(context.Context, handoffsvc.StatusQuery) (*handoffsvc.StatusResult, error)
	Result(context.Context, handoffsvc.ResultQuery) (*handoffsvc.ResultResult, error)
	Operation(context.Context, handoffsvc.OperationQuery) (*handoffsvc.OperationResult, error)
	Create(context.Context, handoffsvc.CreateCommand) (*handoffsvc.CreateResult, error)
	Message(context.Context, handoffsvc.MessageCommand) (*handoffsvc.MessageResult, error)
	Continue(context.Context, handoffsvc.ContinueCommand) (*handoffsvc.ContinueResult, error)
	Stop(context.Context, handoffsvc.StopCommand) (*handoffsvc.StopResult, error)
}

// operation asks one handoff operation and shapes what it answered.
type operation func(context.Context, Tasks, envelope.Request) (shape string, value any, err error)

// Reads are the methods that change nothing.
func Reads(tasks Tasks) map[string]envelope.Method {
	return map[string]envelope.Method{
		"task.handoff.catalogue": served(tasks, "task.handoff.catalogue", "Empty", false, catalogue),
		"task.handoff.list":      served(tasks, "task.handoff.list", "TaskHandoffListRequest", false, list),
		"task.handoff.status":    served(tasks, "task.handoff.status", "TaskHandoffStatusRequest", false, status),
		"task.handoff.result":    served(tasks, "task.handoff.result", "TaskHandoffResultRequest", false, result),
		"task.handoff.operation": served(tasks, "task.handoff.operation", "TaskHandoffOperationRequest", false, stored),
	}
}

// Changes are the methods that may change something.
func Changes(tasks Tasks) map[string]envelope.Method {
	return map[string]envelope.Method{
		"task.handoff.create":   served(tasks, "task.handoff.create", "TaskHandoffCreate", true, create),
		"task.handoff.message":  served(tasks, "task.handoff.message", "TaskHandoffFollow", true, message),
		"task.handoff.continue": served(tasks, "task.handoff.continue", "TaskHandoffFollow", true, proceed),
		"task.handoff.stop":     served(tasks, "task.handoff.stop", "TaskHandoffStop", true, stop),
	}
}

func served(tasks Tasks, name, shape string, effect bool, run operation) envelope.Method {
	return envelope.Method{Shared: !effect, Settles: true, Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		if ctx == nil || wire.RequiresOperationID(name) != (r.OperationID != "") || ipc.ValidateJSON(r.Body) != nil || wire.Validate(shape, r.Body) != nil {
			return envelope.InvalidRequest()
		}
		named, value, err := run(budget.Ending(ctx, r.Ending), tasks, r)
		if err != nil {
			return failure(err)
		}
		out, ok := answer(named, value)
		if !ok {
			return failure(task.ErrUnknown)
		}
		return certain(out, value), nil
	}}
}

func catalogue(ctx context.Context, tasks Tasks, _ envelope.Request) (string, any, error) {
	found, err := tasks.Catalogue(ctx, handoffsvc.CatalogueQuery{})
	if err != nil {
		return "", nil, err
	}
	return "TaskHandoffCatalogue", wireCatalogue(found), nil
}

func list(ctx context.Context, tasks Tasks, r envelope.Request) (string, any, error) {
	var in wire.TaskHandoffListRequest
	if json.Unmarshal(r.Body, &in) != nil {
		return "", nil, task.ErrInvalid
	}
	query := handoffsvc.ListQuery{}
	if in.Limit != nil {
		query.Limit = int(*in.Limit)
	}
	if in.Cursor != nil {
		query.Cursor = *in.Cursor
	}
	found, err := tasks.List(ctx, query)
	if err != nil {
		return "", nil, err
	}
	return "TaskHandoffList", wireList(found), nil
}

func status(ctx context.Context, tasks Tasks, r envelope.Request) (string, any, error) {
	var in wire.TaskHandoffStatusRequest
	if json.Unmarshal(r.Body, &in) != nil {
		return "", nil, task.ErrInvalid
	}
	found, err := tasks.Status(ctx, handoffsvc.StatusQuery{TaskID: in.TaskId, IncludeEvidence: in.IncludeEvidence != nil && *in.IncludeEvidence})
	if err != nil {
		return "", nil, err
	}
	return "TaskHandoffStatus", wireStatus(found), nil
}

func result(ctx context.Context, tasks Tasks, r envelope.Request) (string, any, error) {
	var in wire.TaskHandoffResultRequest
	if json.Unmarshal(r.Body, &in) != nil {
		return "", nil, task.ErrInvalid
	}
	found, err := tasks.Result(ctx, handoffsvc.ResultQuery{TaskID: in.TaskId, DispatchID: in.DispatchId})
	if err != nil {
		return "", nil, err
	}
	return "TaskHandoffResult", wireResult(found), nil
}

// stored reads what became of an operation.
func stored(ctx context.Context, tasks Tasks, r envelope.Request) (string, any, error) {
	var in wire.TaskHandoffOperationRequest
	if json.Unmarshal(r.Body, &in) != nil {
		return "", nil, task.ErrInvalid
	}
	found, err := tasks.Operation(ctx, handoffsvc.OperationQuery{OperationID: in.OperationId})
	if err != nil {
		return "", nil, err
	}
	return "TaskHandoffOperation", wireOperation(found), nil
}

func create(ctx context.Context, tasks Tasks, r envelope.Request) (string, any, error) {
	var in wire.TaskHandoffCreate
	if json.Unmarshal(r.Body, &in) != nil {
		return "", nil, task.ErrInvalid
	}
	made, err := tasks.Create(ctx, handoffsvc.CreateCommand{DeadlineMillis: in.DeadlineMillis, OperationID: r.OperationID, ProjectID: in.ProjectId, ExpectedRevision: in.ExpectedRevision, Message: in.Message})
	if err != nil {
		return "", nil, err
	}
	return "TaskHandoffMutation", wireMutation(made), nil
}

func message(ctx context.Context, tasks Tasks, r envelope.Request) (string, any, error) {
	var in wire.TaskHandoffFollow
	if json.Unmarshal(r.Body, &in) != nil {
		return "", nil, task.ErrInvalid
	}
	sent, err := tasks.Message(ctx, handoffsvc.MessageCommand{DeadlineMillis: in.DeadlineMillis, OperationID: r.OperationID, TaskID: in.TaskId, DispatchID: in.DispatchId, Message: in.Message})
	if err != nil {
		return "", nil, err
	}
	return "TaskHandoffMutation", wireFollow(*sent), nil
}

// proceed starts the next turn of a task.
func proceed(ctx context.Context, tasks Tasks, r envelope.Request) (string, any, error) {
	var in wire.TaskHandoffFollow
	if json.Unmarshal(r.Body, &in) != nil {
		return "", nil, task.ErrInvalid
	}
	started, err := tasks.Continue(ctx, handoffsvc.ContinueCommand{DeadlineMillis: in.DeadlineMillis, OperationID: r.OperationID, TaskID: in.TaskId, DispatchID: in.DispatchId, Message: in.Message})
	if err != nil {
		return "", nil, err
	}
	return "TaskHandoffMutation", wireFollow(handoffsvc.MessageResult(*started)), nil
}

func stop(ctx context.Context, tasks Tasks, r envelope.Request) (string, any, error) {
	var in wire.TaskHandoffStop
	if json.Unmarshal(r.Body, &in) != nil {
		return "", nil, task.ErrInvalid
	}
	stopped, err := tasks.Stop(ctx, handoffsvc.StopCommand{DeadlineMillis: in.DeadlineMillis, OperationID: r.OperationID, TaskID: in.TaskId, DispatchID: in.DispatchId})
	if err != nil {
		return "", nil, err
	}
	return "TaskHandoffStopped", wireStopped(stopped), nil
}
