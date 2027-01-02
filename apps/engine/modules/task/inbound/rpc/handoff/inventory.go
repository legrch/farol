package handoff

import (
	"context"
	"time"

	ownersvc "github.com/legrch/farol/apps/engine/modules/task/app/services/owner"
	wire "github.com/legrch/farol/gen/desktop/v1"
	taskv1 "github.com/legrch/farol/gen/task/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var inventorying = invocation.Call[wire.Empty, *taskv1.HandoffOwnedList]{
	Response: "TaskHandoffOwnedList",
	Ended:    ended[wire.Empty],
}

// List answers the tasks to their owner.
func (o *Owner) List(ctx context.Context, _ *taskv1.HandoffOwnedListRequest) (*taskv1.HandoffOwnedList, error) {
	found, err := o.owned.List(ctx, ownersvc.ListQuery{})
	if err != nil {
		return nil, err
	}
	return inventory(found.Rows), nil
}

func inventory(rows []ownersvc.Row) *taskv1.HandoffOwnedList {
	out := &taskv1.HandoffOwnedList{}
	for _, r := range rows {
		row := &taskv1.HandoffOwnedRow{
			TaskId:            r.TaskID,
			DispatchId:        optional(r.DispatchID),
			Lifecycle:         string(r.Lifecycle),
			Pending:           optional(string(r.Pending)),
			ReportedLifecycle: optional(string(r.Reported)),
			CancelRequested:   r.CancelRequested,
			Folder:            text(r.Folder),
			StartedAt:         utc(r.StartedAt),
			SeenAt:            utc(r.SeenAt),
			CanStop:           r.CanStop,
			ReleasedAt:        utc(r.ReleasedAt),
		}
		if target := r.Release; target.OperationID != "" {
			row.Release = &taskv1.HandoffRelease{
				TaskId:      target.TaskID,
				OperationId: target.OperationID,
				Binding:     target.Binding,
				Revision:    target.Revision,
			}
		}
		out.Rows = append(out.Rows, row)
	}
	return out
}

// utc is nil for a time that is not known.
func utc(millis uint64) *string {
	if millis == 0 {
		return nil
	}
	return optional(timestamp(millis))
}

func timestamp(millis uint64) string {
	return time.UnixMilli(int64(millis)).UTC().Format("2006-01-02T15:04:05.000Z")
}
