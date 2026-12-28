package handoff

import (
	"context"
	"time"

	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	wire "github.com/legrch/farol/gen/desktop/v1"
	taskv1 "github.com/legrch/farol/gen/task/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var inventorying = invocation.Call[wire.Empty, *taskv1.HandoffOwnedList]{
	Request: "Empty", Response: "TaskHandoffOwnedList", Ended: ended[wire.Empty],
}

// List answers the tasks to their owner.
func (o *Owner) List(ctx context.Context, _ *taskv1.HandoffOwnedListRequest) (*taskv1.HandoffOwnedList, error) {
	rows, err := o.owned.List(ctx)
	if err != nil {
		return nil, err
	}
	return inventory(rows), nil
}

func inventory(rows []handoffsvc.OwnedRow) *taskv1.HandoffOwnedList {
	out := &taskv1.HandoffOwnedList{}
	for _, r := range rows {
		out.Rows = append(out.Rows, &taskv1.HandoffOwnedRow{TaskId: r.TaskID, DispatchId: optional(r.DispatchID), Lifecycle: string(r.Lifecycle), Pending: optional(string(r.Pending)),
			ReportedLifecycle: optional(string(r.Reported)), CancelRequested: r.CancelRequested, Folder: text(r.Folder), StartedAt: utc(r.StartedAt), SeenAt: utc(r.SeenAt), CanStop: r.CanStop})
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
