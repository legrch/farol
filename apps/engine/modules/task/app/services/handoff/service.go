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

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Deps are what one engine run composes the handoff's service from, and
// the slot that it serves.
type Deps struct {
	// Rights select methods for this launch. The live slot authorizes each call.
	Rights task.HandoffRights
	// Run counts the calls under way and opens the lifetime that serves them.
	Run capabilityport.HandoffRun
	// Grants is the saved route, which a stored task is read and changed over first.
	Grants    capabilityport.HandoffGrants
	Budget    capabilityport.Budget
	Revisions clientport.Revisions
	Clock     clock.Clock
	// WithDeadline is context.WithDeadline, injected because this layer may not
	// reach it.
	WithDeadline func(context.Context, time.Time) (context.Context, context.CancelFunc)
	// Slot is the connector slot that is served.
	Slot capabilityport.HandoffSlot
}

// For is d serving slot.
func (d Deps) For(slot capabilityport.HandoffSlot) Deps {
	d.Slot = slot
	return d
}

// Service are the operations as the participant of one connector slot asks for
// them. The lease and the publication of the slot are asked before each operation,
// by it, and again before anything is told. Whoever asks names no caller: the call
// is its own.
type Service struct {
	d Deps
}

// New is nil without the right to see, and over a slot that lacks a part.
func New(d Deps) *Service {
	if !d.Rights.See || d.Run == nil || d.Grants == nil || d.Budget == nil || d.Revisions == nil || d.Clock == nil || d.WithDeadline == nil ||
		!d.Slot.Client.Valid() || d.Slot.Project == nil || d.Slot.Read == nil || d.Slot.Write == nil || d.Slot.Published == nil || d.Slot.Stopped == nil {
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
	TaskID          string
	DispatchID      string
	Lifecycle       task.Lifecycle
	Pending         task.Action
	CancelRequested bool
	Revision        uint64
}

func row(found repoport.ProfileTask) Row {
	t := found.Snapshot.Task
	return Row{
		TaskID:          t.ID(),
		DispatchID:      t.DispatchID(),
		Lifecycle:       t.Lifecycle(),
		Pending:         found.Pending,
		CancelRequested: t.CancelRequested(),
		Revision:        found.Snapshot.Revision,
	}
}

// call is one admitted call: what the opened lifetime serves it with and the
// party that asks. It lives for one call of theirs and is never stored.
type call struct {
	*capabilityport.HandoffParts
	by capabilityport.HandoffParty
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
	window := s.d.Budget.Execution(ctx)
	reading, cancel := window.Context, window.Cancel
	defer cancel()
	return leased(reading, s, s.d.Slot.Read, false, false, ask)
}

// changed admits only methods this launch serves. Only a stop may still be
// sent once retirement has begun.
func changed[Out any](ctx context.Context, s *Service, millis string, action task.Action, ask operation[Out]) (*Out, error) {
	if !s.d.Rights.Controls() && !(action == task.Create && s.d.Rights.Creates()) {
		return nil, domain.ErrUnsupported
	}
	leave, err := s.d.Run.Enter(true)
	if err != nil {
		return nil, err
	}
	defer leave()
	budgeted, err := s.d.Budget.Effect(ctx, millis)
	if err != nil {
		return nil, err
	}
	ctx, cancel := budgeted.Context, budgeted.Cancel
	defer cancel()
	// Reading the grant may make the scratch folder, which only a publication that
	// still names a task may cause.
	if s.d.Slot.Published(ctx) != nil {
		return nil, domain.ErrUnavailable
	}
	return leased(ctx, s, s.d.Slot.Write, true, action != task.Cancel, ask)
}

// leased runs one admitted call under a lease of its slot.
func leased[Out any](ctx context.Context, s *Service, lease capabilityport.HandoffLease, effect, starts bool, ask operation[Out]) (*Out, error) {
	deadline, current, err := lease(ctx)
	if err != nil {
		return nil, domain.ErrUnavailable
	}
	// A Stop of the connector ends what is sent for it at once: the grant may still
	// stand while the owner's change waits for this call to return.
	stopped := s.d.Slot.Stopped(ctx)
	// Codex gets less than the lease, so that what it did can still be told.
	bounded, release := s.d.WithDeadline(s.d.Budget.Until(ctx, deadline), deadline)
	defer release()
	granted := func(ctx context.Context) error {
		if current(ctx) != nil || s.d.Slot.Published(ctx) != nil {
			return domain.ErrUnavailable
		}
		return nil
	}
	// The end of the run does so too, and it comes before that of the connector: a
	// change that still waits starts no work after it.
	over := func(ctx context.Context) bool { return stopped(ctx) || starts && s.d.Run.Ending() }
	caller := func(ctx context.Context) error {
		if over(ctx) {
			return domain.ErrUnavailable
		}
		if err := granted(ctx); err != nil {
			return err
		}
		// The lease and the publication may have waited for a lock, and either end may
		// have begun meanwhile.
		if over(ctx) {
			return domain.ErrUnavailable
		}
		return nil
	}
	if caller(bounded) != nil {
		return nil, domain.ErrUnavailable
	}
	parts, err := s.d.Run.Open()
	if err != nil {
		return nil, err
	}
	out, err := ask(bounded, call{parts, capabilityport.HandoffParty{
		Client:  s.d.Slot.Client,
		Caller:  caller,
		Project: s.d.Slot.Project,
		Grants:  s.d.Grants,
	}})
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

// withheld tells nothing of an answer whose caller may no longer have it. A
// change that ran may be stored, by this call or by the one it repeats, whatever
// it answered: it never reads as one that was not.
func withheld(effect bool, err error) error {
	switch {
	case errors.Is(err, capabilityport.ErrHandoffHeld):
		return capabilityport.ErrHandoffHeld
	case effect, errors.Is(err, domain.ErrUnknown):
		return domain.ErrUnknown
	default:
		return domain.ErrUnavailable
	}
}

// The right to be told of a stored row, which the row itself names: no saved
// route says which project, folder or model may be read.

// own reports a row of this owner's Codex that no Chat turn started.
func (c call) own(binding task.Binding, parent task.Parent, admission task.AdmissionBinding) bool {
	return c.by.Client.Owns(admission) && binding.Provider == task.Codex && task.Owned(c.Origin.OwnerID, parent, admission)
}

// asked asks the caller. Nothing is read for one that may not ask.
func asked(ctx context.Context, caller capabilityport.HandoffCaller) error {
	if caller == nil {
		return domain.ErrUnavailable
	}
	return caller(ctx)
}

// told reads a row of ours for a caller, and the grant to tell it under.
func (c call) told(ctx context.Context, taskID string) (*repoport.Snapshot, *capabilityport.HandoffGrant, error) {
	if err := asked(ctx, c.by.Caller); err != nil {
		return nil, nil, err
	}
	if !task.ID(taskID) {
		return nil, nil, domain.ErrInvalid
	}
	found, err := c.Journal.FindTask(ctx, taskID)
	if err != nil {
		return nil, nil, domain.ErrUnknown
	}
	if found == nil || !c.own(found.Task.Binding(), found.Task.Parent(), found.Task.Admission().Binding) {
		return nil, nil, task.Absent(c.Journal.Fenced())
	}
	grant, err := c.Access.Reading(ctx, capabilityport.ReadingParams{
		Party:   c.by,
		Binding: found.Task.Binding(),
	})
	if err != nil {
		return nil, nil, c.concealed(err)
	}
	return found, grant, nil
}

// closing ends a read of one row, also one that failed: the folder, the project
// and the caller are asked again before the answer or the failure of the read is
// told.
func (c call) closing(ctx context.Context, reader *capabilityport.HandoffGrant, failed error) error {
	if err := c.Access.Reread(ctx, capabilityport.RereadParams{
		Party:  c.by,
		Reader: reader,
	}); err != nil {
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
	return domain.ErrUnavailable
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
func (s *Service) witnessing(ctx context.Context, one call, binding task.Binding) *capabilityport.HandoffGrant {
	grant, err := one.Access.Observing(ctx, capabilityport.ObservingParams{
		Route:   s.d.Grants,
		Binding: binding,
		Begin:   s.d.Rights.Create || s.d.Rights.Control,
	})
	if err != nil {
		return nil
	}
	if control, err := one.Access.Covers(ctx, capabilityport.CoversParams{
		Party: one.by,
		Grant: grant,
	}); err != nil || !control {
		return nil
	}
	return grant
}

// observe looks at a stored task over the observing grant, behind the turnstile.
// Without one, while another call is inside, or once the look's time is over, it
// answers what is stored. The grant it returns is nil after such a time, and is
// what may be read over. A caller that has left is told nothing.
func (c call) observe(ctx, looking context.Context, grant *capabilityport.HandoffGrant, found *repoport.Snapshot) (*repoport.Snapshot, *capabilityport.HandoffGrant, bool, error) {
	if grant != nil {
		if release := c.Lifetime.TryHold(looking); release != nil {
			defer release()
			now, err := c.Observation.Find(looking, capabilityport.FindParams{
				Grant:  grant,
				TaskID: found.Task.ID(),
			})
			observed := false
			if err == nil {
				var refreshed *capabilityport.RefreshResult
				refreshed, err = c.Observation.Refresh(looking, capabilityport.RefreshParams{
					Grant:  grant,
					Before: now,
				})
				if err == nil {
					now, observed = refreshed.Snapshot, refreshed.Observed
				}
			}
			if looking.Err() == nil {
				return now, grant, observed, err
			}
			// The look may have stored something.
			if ctx.Err() == nil {
				if found, err = c.Observation.Find(ctx, capabilityport.FindParams{
					Grant:  grant,
					TaskID: found.Task.ID(),
				}); err != nil {
					return nil, nil, false, err
				}
			}
		}
	}
	if ctx.Err() != nil {
		return nil, nil, false, domain.ErrUnavailable
	}
	if looking.Err() != nil {
		grant = nil
	}
	return found, grant, found.Pending == "" && found.Task.Lifecycle() != task.Running, nil
}
