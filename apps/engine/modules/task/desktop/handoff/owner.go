package handoff

// The owner's own methods: every task no Chat turn started, and its stop. They
// are served on the host pipe alone, over the same lifetime as the connector's,
// and ask no right, lease or publication of a slot.

import (
	"context"
	"encoding/json"
	"time"

	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
)

const (
	ownerList = "task.owner.list"
	ownerStop = "task.owner.stop"
)

// Owned are the owner's operations.
type Owned interface {
	List(context.Context) ([]handoffsvc.OwnedRow, error)
	Stop(context.Context, handoffsvc.OwnerStop) (*handoffsvc.StopResult, error)
}

// OwnerMethods are for the host pipe and no other: the connector serves a closed
// list of names that has neither.
func OwnerMethods(owned Owned) map[string]envelope.Method {
	return map[string]envelope.Method{
		ownerList: {Shared: true, Handle: listOwned(owned)},
		// Codex may take its time over an interrupt, and the pipe goes on.
		ownerStop: {Concurrent: true, Handle: stopOwned(owned)},
	}
}

func listOwned(owned Owned) func(context.Context, envelope.Request) (*envelope.Outcome, error) {
	return func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		if ctx == nil || r.OperationID != "" || ipc.ValidateJSON(r.Body) != nil || wire.Validate("Empty", r.Body) != nil {
			return envelope.InvalidRequest()
		}
		rows, err := owned.List(ctx)
		if err != nil {
			return failure(err)
		}
		out, ok := answer("TaskHandoffOwnedList", wireOwned(rows))
		if !ok {
			return failure(task.ErrUnknown)
		}
		return out, nil
	}
}

// stopOwned has the body of task.handoff.stop and its answer.
func stopOwned(owned Owned) func(context.Context, envelope.Request) (*envelope.Outcome, error) {
	return func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		var in wire.TaskHandoffStop
		if ctx == nil || r.OperationID == "" || ipc.ValidateJSON(r.Body) != nil || wire.Validate("TaskHandoffStop", r.Body) != nil || json.Unmarshal(r.Body, &in) != nil {
			return envelope.InvalidRequest()
		}
		stopped, err := owned.Stop(ctx, handoffsvc.OwnerStop{OperationID: r.OperationID, TaskID: in.TaskId, DispatchID: in.DispatchId, DeadlineMillis: in.DeadlineMillis})
		if err != nil {
			return failure(err)
		}
		value := wireStopped(stopped)
		out, ok := answer("TaskHandoffStopped", value)
		if !ok {
			return failure(task.ErrUnknown)
		}
		return certain(out, value), nil
	}
}

func wireOwned(rows []handoffsvc.OwnedRow) wire.TaskHandoffOwnedList {
	out := wire.TaskHandoffOwnedList{Rows: []wire.TaskHandoffOwnedRow{}}
	for _, row := range rows {
		out.Rows = append(out.Rows, wire.TaskHandoffOwnedRow{TaskId: row.TaskID, DispatchId: optional(row.DispatchID), Lifecycle: string(row.Lifecycle), Pending: optional(string(row.Pending)),
			ReportedLifecycle: optional(string(row.Reported)), CancelRequested: row.CancelRequested, Folder: row.Folder, StartedAt: utc(row.StartedAt), SeenAt: utc(row.SeenAt), CanStop: row.CanStop})
	}
	return out
}

// utc is nil for a time that is not known.
func utc(millis uint64) *string {
	if millis == 0 {
		return nil
	}
	return optional(time.UnixMilli(int64(millis)).UTC().Format("2006-01-02T15:04:05.000Z"))
}
