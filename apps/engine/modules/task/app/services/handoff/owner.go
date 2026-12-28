package handoff

// What the owner of the tasks does from the desktop, whatever anyone else is
// granted: see every task that no Chat turn started, and stop one. It asks no
// switch and no grant. A stop is the service's own, with the same proofs of the
// task and of Codex, sent over the owner's way.

import (
	"cmp"
	"context"
	"errors"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Owner serves the owner of one profile lifetime.
type Owner struct {
	d    Dependencies
	ways capability.HandoffOwners
}

// NewOwner needs of d the Origin, Journal, Lifetime and Clock. Grants are never
// asked.
func NewOwner(d Dependencies, ways capability.HandoffOwners) (*Owner, error) {
	if d.Origin == (clientport.ProfileOrigin{}) || d.Journal == nil || d.Lifetime == nil || d.Clock == nil || ways == nil {
		return nil, task.ErrUnavailable
	}
	return &Owner{d: d, ways: ways}, nil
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
}

// List reads the journal and asks no provider. It has at most maxRows rows:
// those that may be at work first, so that the limit never hides one of them
// while fewer work, then the last heard of. A running turn Codex reported as
// ended is not at work, and no stop of it is offered. Rows the journal has no time for
// come last, in the order of their IDs.
func (o *Owner) List(ctx context.Context) ([]OwnedRow, error) {
	stored, err := o.d.Journal.List(ctx)
	if err != nil {
		return nil, task.ErrUnknown
	}
	stored = slices.DeleteFunc(slices.Clone(stored), func(found repo.ProfileTask) bool { return !o.owns(found.Snapshot.Task) })
	idle := func(found repo.ProfileTask) int {
		if t := found.Snapshot.Task; !over(found) && t.Occupies(t.Binding.Writer, found.Snapshot.Pending) {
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
		out := OwnedRow{Row: row(found), Folder: t.Binding.Writer.Path, StartedAt: found.Started, SeenAt: found.Seen}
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

// over says that the report of Codex ends what the task still reads as running.
// It is of the current turn: a message or a stop of that turn may still be
// pending, but a pending start is another turn, of which it says nothing.
func over(found repo.ProfileTask) bool {
	return found.Reported.Terminal() && found.Snapshot.Task.Lifecycle == task.Running &&
		(found.Pending == "" || found.Pending == task.Message || found.Pending == task.Cancel)
}

// owns is visible without a grant.
func (o *Owner) owns(t task.Task) bool {
	return t.Parent == (task.Parent{}) && t.Admission.Binding.OwnerID == o.d.Origin.OwnerID
}

// open says whether there is a way a stop of such a task would be sent over.
func (o *Owner) open(ctx context.Context, binding task.Binding) bool {
	grant, err := o.ways.Owner(ctx, binding)
	// As Stop asks it: under this exact binding, with a proven interrupt.
	return err == nil && grant != nil && grant.Selection != nil && grant.Selection.Binding() == binding &&
		grant.Capabilities.Cancel && o.d.Clock.Now().Before(grant.ExpiresAt)
}

// OwnerStop names the turn to stop. OperationID is a new one for every press.
type OwnerStop struct {
	OperationID, TaskID, DispatchID string
	// DeadlineMillis is that of StopCommand.
	DeadlineMillis string
}

// Stop is always admitted: it needs no grant, lease or switch. It is Service.Stop
// over the owner's way, so Codex is asked once per OperationID. Where that way does
// not pass, the one that proves only Codex and the turn is taken. An error says
// that nothing of this stop is stored or sent only when it is neither
// task.ErrUnknown nor capability.ErrHandoffHeld: without a way, or with a task that
// cannot be stopped.
func (o *Owner) Stop(ctx context.Context, c OwnerStop) (*StopResult, error) {
	if !task.ID(c.OperationID) || !task.ID(c.TaskID) || !task.ID(c.DispatchID) {
		return nil, task.ErrInvalid
	}
	found, err := o.d.Journal.Read(ctx, c.TaskID)
	if err != nil {
		return nil, task.ErrUnknown
	}
	if found == nil || !o.owns(found.Task) {
		return nil, task.ErrNotFound
	}
	out, err := o.stop(ctx, c, way{o.ways.Owner, found.Task.Binding})
	if unproven(err) && ctx.Err() == nil {
		// The journal is asked first again, so what was stored is only told.
		again, failed := o.stop(ctx, c, way{o.ways.Stopping, found.Task.Binding})
		if failed == nil || errors.Is(failed, capability.ErrHandoffHeld) {
			// Held: between the two ways another call took this very stop, and may send it.
			out, err = again, failed
		}
	}
	if err != nil && !errors.Is(err, task.ErrConflict) && !errors.Is(err, capability.ErrHandoffHeld) && o.stored(ctx, c) {
		// An earlier call stored this stop, and it may have been sent.
		return nil, task.ErrUnknown
	}
	return out, err
}

func (o *Owner) stop(ctx context.Context, c OwnerStop, over way) (*StopResult, error) {
	s := &Service{d: o.d}
	s.d.Grants = over
	return s.Stop(ctx, StopCommand{Caller: owner, OperationID: c.OperationID, TaskID: c.TaskID, DispatchID: c.DispatchID})
}

// unproven says that a stop may have failed for what its way proves beyond Codex
// and the turn. The other errors are of the request itself. A refused state may be
// the route's own; the turn's is refused the same over any way.
func unproven(err error) bool {
	if err == nil {
		return false
	}
	for _, own := range []error{task.ErrInvalid, task.ErrNotFound, task.ErrConflict, ErrDispatch, capability.ErrHandoffHeld} {
		if errors.Is(err, own) {
			return false
		}
	}
	return true
}

// stored says that the journal has this stop, or cannot say that it has not.
func (o *Owner) stored(ctx context.Context, c OwnerStop) bool {
	op, err := o.d.Journal.Lookup(context.WithoutCancel(ctx), c.OperationID)
	return err != nil || op != nil && op.Intent.Action == task.Cancel && op.Intent.TaskID == c.TaskID
}

// owner is the desktop's own call: there is no slot or lease that could end.
func owner(context.Context) error { return nil }

// way is the grant the service's stop asks for, read for one binding.
type way struct {
	ask     func(context.Context, task.Binding) (*capability.HandoffGrant, error)
	binding task.Binding
}

func (w way) Current(ctx context.Context) (*capability.HandoffGrant, error) {
	return w.ask(ctx, w.binding)
}
