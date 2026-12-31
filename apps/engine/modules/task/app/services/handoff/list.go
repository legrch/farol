package handoff

import (
	"cmp"
	"context"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// ListQuery asks for up to Limit rows after Cursor. Zero is the maximum.
type ListQuery struct {
	Limit  int
	Cursor string
}

// ListResult has the Cursor of the next page in Next, empty on the last one.
type ListResult struct {
	Rows []Row
	Next string
}

// List reads the journal and asks no provider.
func (s *Service) List(ctx context.Context, q ListQuery) (*ListResult, error) {
	return seen(ctx, s, func(ctx context.Context, one call) (*ListResult, error) {
		if q.Limit < 0 || q.Limit > maxRows || q.Cursor != "" && !task.ID(q.Cursor) {
			return nil, task.ErrInvalid
		}
		if err := asked(ctx, one.by.Caller); err != nil {
			return nil, err
		}
		// No row is asked about for an empty journal, and nothing is told all the
		// same to a participant that is not bound.
		if one.by.Project == nil {
			return nil, task.ErrUnavailable
		}
		limit := q.Limit
		if limit == 0 {
			limit = maxRows
		}
		stored, err := one.Journal.List(ctx)
		if err != nil {
			return nil, task.ErrUnknown
		}
		out := &ListResult{Rows: []Row{}}
		// readers has the grant of each binding asked, nil where its rows are left
		// out, and told those whose rows the answer speaks of.
		readers := map[task.Binding]*capability.HandoffGrant{}
		var told []*capability.HandoffGrant
		for _, found := range stored {
			t := found.Snapshot.Task
			if t.ID <= q.Cursor || !one.own(t.Binding, t.Parent, t.Admission.Binding) {
				continue
			}
			reader, known := readers[t.Binding]
			if !known {
				if reader, err = one.listing(ctx, t.Binding); err != nil {
					return nil, err
				}
				readers[t.Binding] = reader
			}
			if reader == nil {
				continue
			}
			// The row that only says there is a next page is told of too.
			if !slices.Contains(told, reader) {
				told = append(told, reader)
			}
			if len(out.Rows) == limit {
				out.Next = out.Rows[limit-1].TaskID
				break
			}
			out.Rows = append(out.Rows, row(found))
		}
		// Without a row there is no grant to disclose, and the caller is still asked.
		if len(told) == 0 {
			if err := one.by.Caller(ctx); err != nil {
				return nil, err
			}
		}
		for _, reader := range told {
			if err := one.discloseJournal(ctx, reader); err != nil {
				return nil, err
			}
		}
		return out, nil
	})
}

const maxRows = 50

// listing is the reading grant of a listed binding, nil where its rows are left
// out.
func (c call) listing(ctx context.Context, binding task.Binding) (*capability.HandoffGrant, error) {
	reader, err := c.Access.Reading(ctx, c.by, binding)
	switch {
	case task.RowAlone(err):
		return nil, nil
	case err != nil:
		return nil, task.ErrUnavailable
	}
	return reader, nil
}

// discloseJournal ends a list, for one of the grants whose rows it speaks of. A
// grant that is lost by then withholds the whole list, whatever refused it.
func (c call) discloseJournal(ctx context.Context, reader *capability.HandoffGrant) error {
	if c.Access.Reread(ctx, c.by, reader) != nil {
		return task.ErrUnavailable
	}
	return c.by.Caller(ctx)
}

// List reads the journal and asks no provider. It has at most maxRows rows:
// those that may be at work first, so that the limit never hides one of them
// while fewer work, then the last heard of. A running turn Codex reported as
// ended is not at work, and no stop of it is offered. Rows the journal has no time for
// come last, in the order of their IDs.
func (o *ownerCalls) List(ctx context.Context) ([]OwnedRow, error) {
	stored, err := o.d.Journal.List(ctx)
	if err != nil {
		return nil, task.ErrUnknown
	}
	stored = slices.DeleteFunc(slices.Clone(stored), func(found repo.ProfileTask) bool { return !o.owns(found.Snapshot.Task) })
	idle := func(found repo.ProfileTask) int {
		if t := found.Snapshot.Task; !over(found) && t.Occupies(t.Binding.Writer, found.Snapshot.Pending, found.ReleasedAt != 0) {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(stored, func(a, b repo.ProfileTask) int {
		return cmp.Or(cmp.Compare(idle(a), idle(b)), cmp.Compare(b.Seen, a.Seen))
	})
	ways := map[task.Binding]bool{}
	rows := []OwnedRow{}
	for _, found := range stored[:min(len(stored), maxRows)] {
		t := found.Snapshot.Task
		out := OwnedRow{Row: row(found), Folder: t.Binding.Writer.Path, StartedAt: found.Started, SeenAt: found.Seen, ReleasedAt: found.ReleasedAt}
		if id := found.Release.OperationID; id != "" && !o.d.Lifetime.Claimed(id) {
			out.Release = found.Release
		}
		if over(found) {
			out.Reported = found.Reported
		}
		// The way is looked for only where a stop could be asked.
		if !over(found) && t.Allows(task.Cancel, task.Capabilities{Cancel: true}) {
			open, known := ways[t.Binding]
			if !known {
				open = o.open(ctx, t.Binding)
				ways[t.Binding] = open
			}
			out.CanStop = open
		}
		rows = append(rows, out)
	}
	return rows, nil
}

func (d *Desktop) List(ctx context.Context) ([]OwnedRow, error) {
	return own(d.run, false, func(owned ownedTasks) ([]OwnedRow, error) { return owned.List(ctx) })
}

// OwnedRow is a row as its owner is told it. Folder is where the task writes.
// StartedAt and SeenAt are those of repo.ProfileTask. Reported is the end Codex
// reported of a turn that still reads as running, empty otherwise. CanStop says
// that a stop of DispatchID would be asked of Codex now, not that it will be
// taken.
type OwnedRow struct {
	Row
	Folder            string
	StartedAt, SeenAt uint64
	Reported          task.Lifecycle
	CanStop           bool
	Release           task.Release
	ReleasedAt        uint64
}

// over says that the report of Codex ends what the task still reads as running.
// It is of the current turn: a message or a stop of that turn may still be
// pending, but a pending start is another turn, of which it says nothing.
func over(found repo.ProfileTask) bool {
	return found.Reported.Terminal() && found.Snapshot.Task.Lifecycle == task.Running &&
		(found.Pending == "" || found.Pending == task.Message || found.Pending == task.Cancel)
}

// open says whether there is a way a stop of such a task would be sent over.
func (o *ownerCalls) open(ctx context.Context, binding task.Binding) bool {
	grant, err := o.ways.Owner(ctx, binding)
	// As Stop asks it: under this exact binding, with a proven interrupt.
	return err == nil && grant != nil && grant.Selection != nil && grant.Selection.Binding() == binding &&
		grant.Capabilities.Cancel && o.d.Clock.Now().Before(grant.ExpiresAt)
}
