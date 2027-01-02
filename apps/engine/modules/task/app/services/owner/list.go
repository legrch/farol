package owner

import (
	"cmp"
	"context"
	"slices"

	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type ListHandoffsResult struct {
	Rows []Row
}

// ListHandoffs reads the journal and asks no provider. It has at most maxRows rows:
// those that may be at work first, so that the limit never hides one of them
// while fewer work, then the last heard of. A running turn Codex reported as
// ended is not at work, and no stop of it is offered. Rows the journal has no time for
// come last, in the order of their IDs.
func (s *Service) ListHandoffs(ctx context.Context) (*ListHandoffsResult, error) {
	parts, leave, err := s.entered(false)
	if err != nil {
		return nil, err
	}
	defer leave()
	stored, err := parts.Journal.List(ctx)
	if err != nil {
		return nil, domain.ErrUnknown
	}
	stored = slices.DeleteFunc(slices.Clone(stored), func(found repoport.ProfileTask) bool { return !owns(parts, found.Snapshot.Task) })
	idle := func(found repoport.ProfileTask) int {
		if t := found.Snapshot.Task; !over(found) && t.Occupies(t.Binding().Writer, found.Snapshot.Pending, found.ReleasedAt != 0) {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(stored, func(a, b repoport.ProfileTask) int {
		return cmp.Or(cmp.Compare(idle(a), idle(b)), cmp.Compare(b.Seen, a.Seen))
	})
	ways := map[task.Binding]bool{}
	rows := []Row{}
	for _, found := range stored[:min(len(stored), maxRows)] {
		t := found.Snapshot.Task
		out := Row{
			TaskID:          t.ID(),
			DispatchID:      t.DispatchID(),
			Lifecycle:       t.Lifecycle(),
			Pending:         found.Pending,
			CancelRequested: t.CancelRequested(),
			Folder:          t.Binding().Writer.Path,
			StartedAt:       found.Started,
			SeenAt:          found.Seen,
			ReleasedAt:      found.ReleasedAt,
		}
		if id := found.Release.OperationID; id != "" && !parts.Lifetime.Claimed(id) {
			out.Release = found.Release
		}
		if over(found) {
			out.Reported = found.Reported
		}
		// The way is looked for only where a stop could be asked.
		if !over(found) && t.Allows(task.Cancel, task.Capabilities{Cancel: true}) {
			open, known := ways[t.Binding()]
			if !known {
				open = s.open(ctx, t.Binding())
				ways[t.Binding()] = open
			}
			// Where nothing is remembered a stop still looks for Codex.
			out.CanStop = open || s.d.Ways.Reaches()
		}
		rows = append(rows, out)
	}
	return &ListHandoffsResult{Rows: rows}, nil
}

// Row is a task as its owner is told it. DispatchID is empty until its first turn
// is known; Pending is the action whose outcome is not known. Folder is where the
// task writes. StartedAt and SeenAt are those of repo.ProfileTask. Reported is
// the end Codex reported of a turn that still reads as running, empty otherwise.
// CanStop says that Farol will try to ask Codex for a stop of DispatchID, not
// that Codex will be found or take it.
type Row struct {
	TaskID          string
	DispatchID      string
	Lifecycle       task.Lifecycle
	Pending         task.Action
	CancelRequested bool
	Folder          string
	StartedAt       uint64
	SeenAt          uint64
	Reported        task.Lifecycle
	CanStop         bool
	Release         task.Release
	ReleasedAt      uint64
}

const maxRows = 50

// over says that the report of Codex ends what the task still reads as running.
// It is of the current turn: a message or a stop of that turn may still be
// pending, but a pending start is another turn, of which it says nothing.
func over(found repoport.ProfileTask) bool {
	return found.Reported.Terminal() && found.Snapshot.Task.Lifecycle() == task.Running &&
		(found.Pending == "" || found.Pending == task.Message || found.Pending == task.Cancel)
}

// open says whether there is a way a stop of such a task would be sent over.
func (s *Service) open(ctx context.Context, binding task.Binding) bool {
	grant, err := s.d.Ways.Owner(ctx, binding)
	// As Stop asks it: under this exact binding, with a proven interrupt.
	return err == nil && grant != nil && grant.Selection != nil && grant.Selection.Binding() == binding &&
		grant.Capabilities.Cancel && s.d.Clock.Now().Before(grant.ExpiresAt)
}
