package handoff

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

const maxRows = 50

// ListQuery asks for up to Limit rows after Cursor. Zero is the maximum.
type ListQuery struct {
	Caller capability.HandoffCaller
	Limit  int
	Cursor string
}

// ListResult has the Cursor of the next page in Next, empty on the last one.
type ListResult struct {
	Rows []Row
	Next string
}

// Row is a task as the journal has it. DispatchID is empty until its first turn
// is known; Pending is the action whose outcome is not known.
type Row struct {
	TaskID, DispatchID string
	Lifecycle          task.Lifecycle
	Pending            task.Action
	CancelRequested    bool
	Revision           uint64
}

func row(found repo.ProfileTask) Row {
	t := found.Snapshot.Task
	return Row{TaskID: t.ID, DispatchID: t.DispatchID, Lifecycle: t.Lifecycle, Pending: found.Pending, CancelRequested: t.CancelRequested, Revision: found.Snapshot.Revision}
}

// List reads the journal and asks no provider.
func (s *Service) List(ctx context.Context, q ListQuery) (*ListResult, error) {
	if q.Limit < 0 || q.Limit > maxRows || q.Cursor != "" && !task.ID(q.Cursor) {
		return nil, task.ErrInvalid
	}
	grant, err := s.enter(ctx, q.Caller)
	if err != nil {
		return nil, err
	}
	limit := q.Limit
	if limit == 0 {
		limit = maxRows
	}
	stored, err := s.d.Journal.List(ctx)
	if err != nil {
		return nil, task.ErrUnknown
	}
	out := &ListResult{Rows: []Row{}}
	for _, found := range stored {
		t := found.Snapshot.Task
		if t.ID <= q.Cursor || !s.visible(grant, t.Binding, t.Parent, t.Admission.Binding) {
			continue
		}
		if len(out.Rows) == limit {
			out.Next = out.Rows[limit-1].TaskID
			break
		}
		out.Rows = append(out.Rows, row(found))
	}
	if err := s.disclose(ctx, q.Caller, grant); err != nil {
		return nil, err
	}
	return out, nil
}
