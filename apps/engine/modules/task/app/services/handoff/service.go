// Package handoff lets the participant of a granted connector see the owner's
// coding tasks that no Chat turn started, start one, steer it, follow it up and
// stop it. The rules of who may see and do what are here and in the capabilities
// it asks; how a task is written stays with the Task service.
//
// "Accepted" says that the journal has the intent. "Started" is another fact: a
// known receipt that names a Codex turn.
package handoff

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/port/clock"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	codexdomain "github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Dependencies are what one engine run composes the handoff's service from, and
// the slot that it serves.
type Dependencies struct {
	// Rights select methods for this launch. The live slot authorizes each call.
	Rights task.HandoffRights
	// Run counts the calls under way and opens the lifetime that serves them.
	Run capability.HandoffRun
	// Grants is the saved route: a change of a connector goes over it.
	Grants    capability.HandoffGrants
	Budget    capability.Budget
	Revisions clientport.Revisions
	Clock     clock.Clock
	// WithDeadline is context.WithDeadline, injected because this layer may not
	// reach it.
	WithDeadline func(context.Context, time.Time) (context.Context, context.CancelFunc)
	// Slot is the connector slot that is served.
	Slot capability.HandoffSlot
}

// Service are the operations as the participant of one connector slot asks for
// them. The lease and the publication of the slot are asked before each operation,
// by it, and again before anything is told. Whoever asks names no caller: the call
// is its own.
type Service struct{ d Dependencies }

// New is nil without the right to see, and over a slot that lacks a part.
func New(d Dependencies) *Service {
	if !d.Rights.See || d.Run == nil || d.Grants == nil || d.Budget == nil || d.Revisions == nil || d.Clock == nil || d.WithDeadline == nil ||
		d.Slot.Project == nil || d.Slot.Read == nil || d.Slot.Write == nil || d.Slot.Published == nil || d.Slot.Stopped == nil {
		return nil
	}
	return &Service{d: d}
}

// Rights select the methods that are served: none by a nil service. See serves
// the reads: catalogue, list, status, result and operation.
func Rights(s *Service) task.HandoffRights {
	if s == nil {
		return task.HandoffRights{}
	}
	return s.d.Rights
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

// call is one admitted call: what the opened lifetime serves it with and the
// party that asks. It lives for one call of theirs and is never stored.
type call struct {
	*capability.HandoffParts
	by capability.HandoffParty
}

// operation is one use case over an admitted call.
type operation[Out any] func(context.Context, call) (*Out, error)

// seen admits one read.
func seen[Out any](ctx context.Context, s *Service, ask operation[Out]) (*Out, error) {
	leave, err := s.d.Run.Enter(false)
	if err != nil {
		return nil, err
	}
	defer leave()
	// A read leaves nothing to settle, so an owner's Stop ends all of it.
	reading, cancel := s.d.Budget.Execution(ctx)
	defer cancel()
	return leased(reading, s, s.d.Slot.Read, false, false, ask)
}

// changed admits only methods this launch serves. Only a stop may still be
// sent once retirement has begun.
func changed[Out any](ctx context.Context, s *Service, millis string, action task.Action, ask operation[Out]) (*Out, error) {
	if !s.d.Rights.Controls() && !(action == task.Create && s.d.Rights.Creates()) {
		return nil, task.ErrUnsupported
	}
	leave, err := s.d.Run.Enter(true)
	if err != nil {
		return nil, err
	}
	defer leave()
	ctx, cancel, err := s.d.Budget.Effect(ctx, millis)
	if err != nil {
		return nil, err
	}
	defer cancel()
	// Reading the grant may make the scratch folder, which only a publication that
	// still names a task may cause.
	if s.d.Slot.Published(ctx) != nil {
		return nil, task.ErrUnavailable
	}
	// A start works in a folder of its own choice, whatever the saved route may.
	if action == task.Create || s.writes(ctx) {
		return leased(ctx, s, s.d.Slot.Write, true, action != task.Cancel, ask)
	}
	// The publication may change while we take the lease. A read lease
	// can never carry a later workspace-write selection.
	reader := *s
	reader.d.Slot.Project = func(ctx context.Context, project publication.AgentProject) (bool, error) {
		if project.Sandbox != codexdomain.ReadOnly {
			return false, task.ErrUnavailable
		}
		return s.d.Slot.Project(ctx, project)
	}
	return leased(ctx, &reader, reader.d.Slot.Read, true, action != task.Cancel, ask)
}

// leased runs one admitted call under a lease of its slot.
func leased[Out any](ctx context.Context, s *Service, lease capability.HandoffLease, effect, starts bool, ask operation[Out]) (*Out, error) {
	deadline, current, err := lease(ctx)
	if err != nil {
		return nil, task.ErrUnavailable
	}
	// A Stop of the connector ends what is sent for it at once: the grant may still
	// stand while the owner's change waits for this call to return.
	stopped := s.d.Slot.Stopped(ctx)
	// Codex gets less than the lease, so that what it did can still be told.
	bounded, release := s.d.WithDeadline(s.d.Budget.Until(ctx, deadline), deadline)
	defer release()
	granted := func(ctx context.Context) error {
		if current(ctx) != nil || s.d.Slot.Published(ctx) != nil {
			return task.ErrUnavailable
		}
		return nil
	}
	// The end of the run does so too, and it comes before that of the connector: a
	// change that still waits starts no work after it.
	over := func(ctx context.Context) bool { return stopped(ctx) || starts && s.d.Run.Ending() }
	caller := func(ctx context.Context) error {
		if over(ctx) {
			return task.ErrUnavailable
		}
		if err := granted(ctx); err != nil {
			return err
		}
		// The lease and the publication may have waited for a lock, and either end may
		// have begun meanwhile.
		if over(ctx) {
			return task.ErrUnavailable
		}
		return nil
	}
	if caller(bounded) != nil {
		return nil, task.ErrUnavailable
	}
	parts, err := s.d.Run.Open()
	if err != nil {
		return nil, err
	}
	out, err := ask(bounded, call{parts, capability.HandoffParty{Caller: caller, Project: s.d.Slot.Project, Grants: s.d.Grants}})
	// A Stop alone withholds nothing here. The operation answered under it: a
	// change it did not store as unavailable, a stored one as unknown.
	if granted(bounded) != nil {
		return nil, withheld(effect, err)
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}

// writes is true unless the grant of the moment is known not to write.
func (s *Service) writes(ctx context.Context) bool {
	grant, err := s.d.Grants.Current(ctx)
	return err != nil || grant == nil || grant.Sandbox != "read-only"
}

// withheld tells nothing of an answer whose caller may no longer have it. A
// change that ran may be stored, by this call or by the one it repeats, whatever
// it answered: it never reads as one that was not.
func withheld(effect bool, err error) error {
	switch {
	case errors.Is(err, capability.ErrHandoffHeld):
		return capability.ErrHandoffHeld
	case effect, errors.Is(err, task.ErrUnknown):
		return task.ErrUnknown
	default:
		return task.ErrUnavailable
	}
}

// The right to be told of a stored row, which the row itself names: no saved
// route says which project, folder or model may be read.

// own reports a row of this owner's Codex that no Chat turn started.
func (c call) own(binding task.Binding, parent task.Parent, admission task.AdmissionBinding) bool {
	return binding.Provider == task.Codex && task.Owned(c.Origin.OwnerID, parent, admission)
}

// asked asks the caller. Nothing is read for one that may not ask.
func asked(ctx context.Context, caller capability.HandoffCaller) error {
	if caller == nil {
		return task.ErrUnavailable
	}
	return caller(ctx)
}

// told reads a row of ours for a caller, and the grant to tell it under.
func (c call) told(ctx context.Context, taskID string) (*repo.Snapshot, *capability.HandoffGrant, error) {
	if err := asked(ctx, c.by.Caller); err != nil {
		return nil, nil, err
	}
	if !task.ID(taskID) {
		return nil, nil, task.ErrInvalid
	}
	found, err := c.Journal.Read(ctx, taskID)
	if err != nil {
		return nil, nil, task.ErrUnknown
	}
	if found == nil || !c.own(found.Task.Binding, found.Task.Parent, found.Task.Admission.Binding) {
		return nil, nil, task.Absent(c.Journal.Fenced())
	}
	grant, err := c.Access.Reading(ctx, c.by, found.Task.Binding)
	if err != nil {
		return nil, nil, c.concealed(err)
	}
	return found, grant, nil
}

// closing ends a read of one row, also one that failed: the folder, the project
// and the caller are asked again before the answer or the failure of the read is
// told.
func (c call) closing(ctx context.Context, reader *capability.HandoffGrant, failed error) error {
	if err := c.Access.Reread(ctx, c.by, reader); err != nil {
		return c.concealed(err)
	}
	if err := c.by.Caller(ctx); err != nil {
		return err
	}
	return failed
}

// concealed is the refusal a reader of one row is told. A row that is refused for
// itself answers as one that never was.
func (c call) concealed(err error) error {
	if task.RowAlone(err) {
		return task.Absent(c.Journal.Fenced())
	}
	return task.ErrUnavailable
}

// The grant over which Codex may be asked about a stored row, and the time a
// read gives the look at it.

const (
	// lookBudget is all that a look at a stored row takes from a read.
	lookBudget = 12 * time.Second
	// answerBudget is left of the caller's time to answer the stored row.
	answerBudget = 2 * time.Second
)

// looking is the context of one look: a slow or failed one never costs the
// stored answer.
func (s *Service) looking(ctx context.Context) (context.Context, context.CancelFunc) {
	end := s.d.Clock.Now().Add(lookBudget)
	if deadline, ok := ctx.Deadline(); ok && deadline.Add(-answerBudget).Before(end) {
		end = deadline.Add(-answerBudget)
	}
	return s.d.WithDeadline(ctx, end)
}

// witnessing is observing for the participant of a slot, who has to control the
// folder too. It is nil where there is none: that fails no read of stored facts.
// It is asked for before the turnstile, for finding a Codex takes seconds. A
// launch that may only see starts no server.
func (s *Service) witnessing(ctx context.Context, one call, binding task.Binding) *capability.HandoffGrant {
	grant, err := one.Access.Observing(ctx, s.d.Grants, binding, s.d.Rights.Create || s.d.Rights.Control)
	if err != nil {
		return nil
	}
	if control, err := one.Access.Covers(ctx, one.by, grant); err != nil || !control {
		return nil
	}
	return grant
}

// observe looks at a stored task over the observing grant, behind the turnstile.
// Without one, while another call is inside, or once the look's time is over, it
// answers what is stored. The grant it returns is nil after such a time, and is
// what may be read over. A caller that has left is told nothing.
func (c call) observe(ctx, looking context.Context, grant *capability.HandoffGrant, found *repo.Snapshot) (*repo.Snapshot, *capability.HandoffGrant, bool, error) {
	if grant != nil {
		if release := c.Lifetime.TryHold(looking); release != nil {
			defer release()
			now, err := c.Observation.Find(looking, grant, found.Task.ID)
			observed := false
			if err == nil {
				now, observed, err = c.Observation.Refresh(looking, grant, now)
			}
			if looking.Err() == nil {
				return now, grant, observed, err
			}
			// The look may have stored something.
			if ctx.Err() == nil {
				if found, err = c.Observation.Find(ctx, grant, found.Task.ID); err != nil {
					return nil, nil, false, err
				}
			}
		}
	}
	if ctx.Err() != nil {
		return nil, nil, false, task.ErrUnavailable
	}
	if looking.Err() != nil {
		grant = nil
	}
	return found, grant, found.Pending == "" && found.Task.Lifecycle != task.Running, nil
}
