// Package handoff lets the participant of a granted connector see the owner's
// coding tasks that no Chat turn started, start one, steer it, follow it up and
// stop it. The rules of who may see and do what are here; how a task is written
// stays with the Task service.
//
// "Accepted" says that the journal has the intent. "Started" is another fact: a
// known receipt that names a Codex turn.
package handoff

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	codexdomain "github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// ErrRevision refuses a create for another revision than the folder is at.
var ErrRevision = errors.New("TASK_REVISION_CHANGED")

// Dependencies are the ports of one profile lifetime. Origin is that lifetime's.
type Dependencies struct {
	Origin    codexdomain.ProfileOrigin
	Journal   repo.ProfileJournal
	Lifetime  capability.HandoffLifetime
	Grants    capability.HandoffGrants
	Revisions clientport.Revisions
	IDs       clientport.IDs
	Clock     clientport.Clock
}

type Service struct {
	d       Dependencies
	project capability.ProjectAccess
	watch   func()
}

func New(d Dependencies) (*Service, error) {
	if d.Origin == (codexdomain.ProfileOrigin{}) || d.Journal == nil || d.Lifetime == nil || d.Grants == nil || d.Revisions == nil || d.IDs == nil || d.Clock == nil {
		return nil, task.ErrUnavailable
	}
	return &Service{d: d}, nil
}

// Call is the operations of one caller. It lives for one call of theirs and is
// never stored.
type Call struct {
	s      *Service
	caller capability.HandoffCaller
}

// For binds a caller to a service. Connector composition binds the live slot
// before constructing this call. Desktop Stop uses its own owner authority.
func For(s *Service, caller capability.HandoffCaller) Call { return Call{s: s, caller: caller} }

// enter asks the caller, then reads the live grant. Nothing is read for a caller
// that may not see.
func (s *Service) enter(ctx context.Context, caller capability.HandoffCaller) (*capability.HandoffGrant, error) {
	if caller == nil {
		return nil, task.ErrUnavailable
	}
	if err := caller(ctx); err != nil {
		return nil, err
	}
	grant, err := s.granted(ctx)
	if err != nil {
		return nil, err
	}
	control, err := s.checkProject(ctx, grant)
	if err != nil {
		return nil, err
	}
	// A reader without a usable shell may only consult the saved journal.
	current := *grant
	current.Control = grant.Control && control
	return &current, nil
}

func (s *Service) checkProject(ctx context.Context, g *capability.HandoffGrant) (bool, error) {
	if s.project == nil {
		return false, task.ErrUnavailable
	}
	b := g.Selection.Binding()
	project := publication.AgentProject{
		OwnerID: g.Origin.OwnerID, Generation: g.ComputerGeneration, WorkspaceID: b.WorkspaceID,
		Root: b.Writer.Path, GitCommonDirectory: b.Writer.GitCommonDirectory, Sandbox: g.Sandbox,
	}
	if b.Project.GitCommonDirectory != project.GitCommonDirectory {
		return false, task.ErrUnavailable
	}
	return s.project(ctx, project)
}

// granted reads the live grant.
func (s *Service) granted(ctx context.Context) (*capability.HandoffGrant, error) {
	grant, err := s.d.Grants.Current(ctx)
	if err != nil || grant == nil || grant.Selection == nil || grant.Authority == nil || grant.Origin != s.d.Origin || !grant.See || !s.d.Clock.Now().Before(grant.ExpiresAt) {
		return nil, task.ErrUnavailable
	}
	return grant, nil
}

// Stored rows need the same publication, participant and physical folder.
// They carry no authority to open a provider connection.
func (s *Service) discloseJournal(ctx context.Context, caller capability.HandoffCaller, grant *capability.HandoffGrant) error {
	reader := *grant
	reader.Control = false
	return s.disclose(ctx, caller, &reader)
}

// disclose rechecks the publication and the live slot after the read.
func (s *Service) disclose(ctx context.Context, caller capability.HandoffCaller, grant *capability.HandoffGrant) error {
	recheck := grant.Authority.Recheck
	if !grant.Control {
		recheck = grant.RecheckJournal
		if recheck == nil {
			return task.ErrUnavailable
		}
	}
	if err := recheck(ctx, grant.Selection.Binding()); err != nil {
		return err
	}
	control, err := s.checkProject(ctx, grant)
	if err != nil || grant.Control && !control {
		return task.ErrUnavailable
	}
	if !s.d.Clock.Now().Before(grant.ExpiresAt) {
		return task.ErrUnavailable
	}
	return caller(ctx)
}

// visible is the one rule of what a grant shows: a task of this owner, started
// by no Chat turn, under the granted project, folder, model and policy.
func (s *Service) visible(grant *capability.HandoffGrant, binding task.Binding, parent task.Parent, admission task.AdmissionBinding) bool {
	return parent == (task.Parent{}) && admission.OwnerID == s.d.Origin.OwnerID && grant.Selection.Binding().Same(binding)
}

// find reads a visible task. A hidden one answers as one that never was.
func (s *Service) find(ctx context.Context, grant *capability.HandoffGrant, taskID string) (*repo.Snapshot, error) {
	if !task.ID(taskID) {
		return nil, task.ErrInvalid
	}
	found, err := s.d.Journal.Read(ctx, taskID)
	if err != nil {
		return nil, task.ErrUnknown
	}
	if found == nil || !s.visible(grant, found.Task.Binding, found.Task.Parent, found.Task.Admission.Binding) {
		return nil, task.ErrNotFound
	}
	return found, nil
}

// operation is find for an operation.
func (s *Service) operation(ctx context.Context, grant *capability.HandoffGrant, operationID string) (*repo.Operation, error) {
	if !task.ID(operationID) {
		return nil, task.ErrInvalid
	}
	found, err := s.d.Journal.Lookup(ctx, operationID)
	if err != nil {
		return nil, task.ErrUnknown
	}
	if found == nil || !s.visible(grant, found.Intent.Binding, found.Intent.Parent, found.Intent.Admission) {
		return nil, task.ErrNotFound
	}
	return found, nil
}

// scope rebuilds the turn of a stored admission, in this run or an earlier one.
func scope(grant *capability.HandoffGrant, a task.AdmissionBinding) capability.HandoffScope {
	return capability.HandoffScope{Grant: grant, Turn: task.CurrentBinding{OwnerID: a.OwnerID, SessionID: a.SessionID, TaskID: a.TaskID, TaskEpoch: a.TaskEpoch, ParticipantID: a.ParticipantID, TurnID: a.TurnID}}
}

// refresh asks Codex about an unknown outcome and a running turn, and stores what
// it saw. Observed says that the task is as it is now: it has ended, or its turn
// was just seen. The caller holds the lifetime's turnstile.
func (s *Service) refresh(ctx context.Context, grant *capability.HandoffGrant, before *repo.Snapshot) (now *repo.Snapshot, observed bool, err error) {
	if before.Pending != "" {
		settled, running, err := s.settle(ctx, grant, before)
		if err != nil {
			return before, false, nil
		}
		if before = settled; before.Pending != "" {
			return before, running, nil
		}
	}
	if before.Task.Lifecycle != task.Running {
		return before, true, nil
	}
	var storeErr error
	failed := s.d.Lifetime.Read(ctx, scope(grant, before.Task.Admission.Binding), func(ctx context.Context, turn capability.HandoffTurn, route repo.SelectedJournal) error {
		seen, err := look(ctx, turn, grant.Selection.Binding(), before.Task.Reference)
		if err != nil {
			return err
		}
		next, err := before.Task.Observe(seen.Reference, seen.Lifecycle, seen.Result)
		if err != nil {
			return err
		}
		// Read can reconnect on a provider failure. Never repeat a journal
		// write whose outcome is unknown, or publish an unchanged poll.
		if next != before.Task {
			storeErr = route.Observe(context.WithoutCancel(ctx), *before, next)
		}
		return nil
	})
	if failed != nil || storeErr != nil {
		return before, false, nil
	}
	now, err = s.find(ctx, grant, before.Task.ID)
	return now, err == nil, err
}

// look reads one turn, under the binding of today: the volume may have been
// renumbered since the turn was started.
func look(ctx context.Context, turn capability.HandoffTurn, binding task.Binding, at task.Reference) (clientport.Observation, error) {
	seen, err := turn.Observe(ctx, binding, at)
	if err == nil && (seen.Reference != at || seen.Lifecycle != task.Running && !seen.Lifecycle.Terminal()) {
		err = task.ErrIdentity
	}
	return seen, err
}

// A read-only slot sees the journal. Only a controller holding the turnstile
// may settle a pending operation or refresh a running turn.
func (s *Service) latest(ctx context.Context, grant *capability.HandoffGrant, taskID string) (*repo.Snapshot, bool, error) {
	var release func()
	if grant.Control {
		release = s.d.Lifetime.TryHold(ctx)
		if release != nil {
			defer release()
		}
	}
	found, err := s.find(ctx, grant, taskID)
	if err != nil {
		return nil, false, err
	}
	if release == nil {
		return found, found.Pending == "" && found.Task.Lifecycle != task.Running, nil
	}
	return s.refresh(ctx, grant, found)
}

// ErrDispatch refuses a change of another turn than the task is at.
var ErrDispatch = errors.New("TASK_DISPATCH_CHANGED")

func (s *Service) follow(ctx context.Context, grant *capability.HandoffGrant, effect *capability.HandoffEffect) (none capability.HandoffScope, err error) {
	found, err := s.find(ctx, grant, effect.TaskID)
	if err != nil {
		return none, err
	}
	if found, _, err = s.refresh(ctx, grant, found); err != nil {
		return none, task.ErrUnavailable // Nothing of this change is stored.
	}
	if err := s.allowed(ctx, grant, found, effect); err != nil {
		return none, err
	}
	turn := scope(grant, found.Task.Admission.Binding)
	if effect.Action == task.Continue {
		if err := s.idle(ctx, grant); err != nil {
			return none, err
		}
		turn.Turn.TaskEpoch++
		if turn.Turn.TurnID, err = s.d.IDs.New(); err != nil {
			return none, task.ErrUnavailable
		}
	}
	return turn, nil
}

// allowed refuses what the status of the task does not offer.
func (s *Service) allowed(ctx context.Context, grant *capability.HandoffGrant, found *repo.Snapshot, effect *capability.HandoffEffect) error {
	if found.Task.DispatchID != "" && found.Task.DispatchID != effect.DispatchID {
		return ErrDispatch
	}
	if !controls(grant).Supports(effect.Action) {
		return task.ErrUnsupported
	}
	if !s.now(ctx, grant, found).Supports(effect.Action) {
		return task.ErrState
	}
	return nil
}

// No turn can be requested before its thread is durable. Claim the original
// operation before checking the journal again, without opening a provider.
func (s *Service) rejectUnstarted(ctx context.Context, before repo.Snapshot) error {
	if before.Task.Admission.Binding.OwnerID != s.d.Origin.OwnerID {
		return task.ErrNotFound
	}
	done, err := s.d.Lifetime.Claim(before.Pending, owner)
	if err != nil {
		return err
	}
	defer done()
	return s.d.Journal.RejectUnstarted(ctx, before)
}

// settle stores progress and the verdict under the lifetime's turnstile.
// A read can reconnect. A failed journal write must never be repeated.
func (s *Service) settle(ctx context.Context, grant *capability.HandoffGrant, before *repo.Snapshot) (*repo.Snapshot, bool, error) {
	op, err := s.operation(ctx, grant, before.Pending)
	if err != nil {
		return nil, false, err
	}
	if op.Intent.Action == task.Create && op.Lineage == (task.Reference{}) {
		if err := s.rejectUnstarted(ctx, *before); err != nil {
			return nil, false, err
		}
		now, err := s.find(ctx, grant, before.Task.ID)
		return now, false, err
	}
	var storeErr error
	var running bool
	err = s.d.Lifetime.Read(ctx, scope(grant, op.Intent.Admission), func(ctx context.Context, turn capability.HandoffTurn, route repo.SelectedJournal) error {
		record := func(at task.Reference) error {
			storeErr = route.Progress(context.WithoutCancel(ctx), op.Intent.OperationID, at)
			if storeErr == nil {
				op.Lineage = at
			}
			return storeErr
		}
		receipt, seenRunning, err := learn(ctx, turn, grant.Selection.Binding(), op, record)
		if storeErr != nil {
			return nil
		}
		running = seenRunning
		if err != nil || receipt.State == task.Uncertain {
			return err
		}
		next, err := task.Pending(before.Task, op.Intent).Apply(receipt)
		if err != nil {
			return err
		}
		storeErr = route.Finish(context.WithoutCancel(ctx), op.Intent.OperationID, receipt, next)
		return nil
	})
	if storeErr != nil {
		return nil, false, storeErr
	}
	if err != nil {
		return nil, false, err
	}
	now, err := s.find(ctx, grant, before.Task.ID)
	return now, running, err
}

// learn reads what became of a lost answer. Running says that a message or a stop
// stays unknown because its turn was just seen to run.
func learn(ctx context.Context, turn capability.HandoffTurn, binding task.Binding, op *repo.Operation, record func(task.Reference) error) (receipt task.Receipt, running bool, err error) {
	unknown := task.Receipt{State: task.Uncertain}
	i, at := op.Intent, op.Lineage
	if i.Action == task.Message || i.Action == task.Cancel {
		taken := task.Receipt{State: task.Known, Reference: i.Expected, Lifecycle: task.Running, CancelRequested: i.Action == task.Cancel}
		if at == i.Expected {
			return taken, false, nil // Recorded only once Codex had taken it.
		}
		// The text of the turn is not wanted, and a turn too large to tell it
		// must still be searched.
		lifecycle, err := turn.Lifecycle(ctx, binding, i.Expected)
		if err == nil && lifecycle != task.Running && !lifecycle.Terminal() {
			err = task.ErrIdentity
		}
		if err != nil {
			return unknown, false, err
		}
		// Read after the look, an ended turn holds all it will ever hold.
		var unread error
		if i.Action == task.Message {
			found, err := turn.Steered(ctx, binding, i.Expected, i.OperationID)
			if found && err == nil {
				return taken, false, nil
			}
			if err != nil && !errors.Is(err, task.ErrUnsupported) {
				unread = err
			}
		}
		switch {
		case lifecycle == task.Running:
			return unknown, true, nil
		case unread != nil:
			return unknown, false, unread
		case i.Action == task.Cancel && lifecycle == task.Interrupted:
			return taken, false, nil
		}
		// Codex may have taken a stop too, and the turn have ended before it acted.
		return task.Receipt{State: task.Rejected, Code: task.NeverKnown}, false, nil
	}
	if !at.Complete(task.Codex) {
		if i.Action == task.Continue {
			at = i.Expected
		}
		// An operation is sent once, so its ID names one message for good.
		started, found, err := turn.NewTurn(ctx, binding, at, i.OperationID)
		if err != nil || !found {
			return unknown, false, err
		}
		at.TurnID = started
		if !at.Complete(task.Codex) {
			return unknown, false, task.ErrIdentity
		}
		// The start is proved even if the separate observation fails.
		if err := record(at); err != nil {
			return unknown, false, err
		}
	}
	seen, err := look(ctx, turn, binding, at)
	if err != nil {
		return unknown, false, err
	}
	return task.Receipt{State: task.Known, Reference: at, Lifecycle: seen.Lifecycle, Result: seen.Result}, false, nil
}

// Retire takes no call any more, waits for the changes under way, ends the
// lifetime, which cuts the reads, and joins them, all within one budget. Of those
// changes only a stop still sends anything. A change or a call that outlasts its
// wait leaves the outcome unknown; the lifetime ends all the same, and its end
// fences what that call can still write. The handoff is ended once: every later
// Retire tells what the first did.
func (r *Run) Retire(ctx context.Context) error {
	if r == nil {
		return nil
	}
	r.ending.do(func() { r.told = r.end(ctx) })
	return r.told
}

// Settle takes no call any more and waits for the changes under way, which is
// the first part of Retire and of its budget. The run asks for it alone where it
// then withdraws the publication: what a change came to is recorded under that.
func (r *Run) Settle(ctx context.Context) {
	if r == nil {
		return
	}
	r.settling.do(func() {
		r.mu.lock()
		r.closed = true
		if r.stopReading != nil {
			r.stopReading()
		}
		changes := r.changes.drained()
		r.mu.unlock()
		began := r.clock.Now()
		wait, cancel := r.within(ctx, began.Add(r.patience))
		defer cancel()
		r.settled = await(wait, changes)
		r.left = r.total - r.clock.Now().Sub(began)
	})
}

func (r *Run) end(ctx context.Context) error {
	r.Settle(ctx)
	r.mu.lock()
	// Without the connector's operations only an owner's call opens a lifetime.
	// Where there was none, the end of the lifetime is not the handoff's to bring
	// on.
	used := r.rights.See || r.ownerCalled
	calls := r.calls.drained()
	r.mu.unlock()
	if !used {
		return nil
	}
	// The end of the lifetime is not cut short by the wait for the changes.
	bounded, stop := r.within(context.WithoutCancel(ctx), r.clock.Now().Add(r.left))
	defer stop()
	var unfinished error
	if !r.settled {
		unfinished = task.ErrUnknown
	}
	return errors.Join(unfinished, r.retire(bounded, func(ctx context.Context) bool { return await(ctx, calls) }))
}

// retiring says that the end of the handoff began.
func (r *Run) retiring() bool {
	r.mu.lock()
	defer r.mu.unlock()
	return r.closed
}

// Connector are the operations as the participant of one connector slot asks for
// them. The lease and the publication of the slot are asked before each operation,
// by it, and again before anything is told. Whoever asks names no caller: the call
// is its own.
type Connector struct {
	run  *Run
	slot capability.HandoffSlot
}

// Over is nil without the right to see, and over a slot that lacks a part.
func (r *Run) Over(slot capability.HandoffSlot) *Connector {
	if r == nil || !r.rights.See || slot.Project == nil || slot.Read == nil || slot.Write == nil || slot.Published == nil || slot.Stopped == nil {
		return nil
	}
	return &Connector{run: r, slot: slot}
}

// Sees says that the reads are served: catalogue, list, status, result and
// operation.
func (c *Connector) Sees() bool { return c != nil }

// Creates selects the start method independently of later controls.
func (c *Connector) Creates() bool { return c != nil && (c.run.rights.Create || c.run.rights.Control) }

// Controls selects message, continue and stop as well.
func (c *Connector) Controls() bool { return c != nil && c.run.rights.Control }

// operation asks one operation of the lifetime, bound to its caller.
type operation[Out any] func(context.Context, calls) (*Out, error)

// seen admits one read.
func seen[Out any](ctx context.Context, c *Connector, ask operation[Out]) (*Out, error) {
	if !c.run.enter(false, false) {
		return nil, task.ErrUnavailable
	}
	defer c.run.leave(false)
	// A read leaves nothing to settle, so an owner's Stop ends all of it.
	reading, cancel := c.run.budget.Execution(ctx)
	defer cancel()
	return leased(reading, c, c.slot.Read, false, false, ask)
}

// changed admits only methods this launch serves. Only a stop may still be
// sent once retirement has begun.
func changed[Out any](ctx context.Context, c *Connector, millis string, action task.Action, ask operation[Out]) (*Out, error) {
	if !c.Controls() && !(action == task.Create && c.Creates()) {
		return nil, task.ErrUnsupported
	}
	if !c.run.enter(true, false) {
		return nil, task.ErrUnavailable
	}
	defer c.run.leave(true)
	ctx, cancel, err := c.run.bounded(ctx, millis)
	if err != nil {
		return nil, err
	}
	defer cancel()
	// Reading the grant may make the scratch folder, which only a publication that
	// still names a task may cause.
	if c.slot.Published(ctx) != nil {
		return nil, task.ErrUnavailable
	}
	if c.run.writes(ctx) {
		return leased(ctx, c, c.slot.Write, true, action != task.Cancel, ask)
	}
	// The publication may change while we take the lease. A read lease
	// can never carry a later workspace-write selection.
	reader := *c
	reader.slot.Project = func(ctx context.Context, project publication.AgentProject) (bool, error) {
		if project.Sandbox != codexdomain.ReadOnly {
			return false, task.ErrUnavailable
		}
		return c.slot.Project(ctx, project)
	}
	return leased(ctx, &reader, reader.slot.Read, true, action != task.Cancel, ask)
}

// leased runs one admitted call under a lease of its slot.
func leased[Out any](ctx context.Context, c *Connector, lease capability.HandoffLease, effect, starts bool, ask operation[Out]) (*Out, error) {
	deadline, current, err := lease(ctx)
	if err != nil {
		return nil, task.ErrUnavailable
	}
	// A Stop of the connector ends what is sent for it at once: the grant may still
	// stand while the owner's change waits for this call to return.
	stopped := c.slot.Stopped(ctx)
	// Codex gets less than the lease, so that what it did can still be told.
	bounded, release := c.run.within(c.run.budget.Until(ctx, deadline), deadline)
	defer release()
	granted := func(ctx context.Context) error {
		if current(ctx) != nil || c.slot.Published(ctx) != nil {
			return task.ErrUnavailable
		}
		return nil
	}
	// The end of the run does so too, and it comes before that of the connector: a
	// change that still waits starts no work after it.
	over := func(ctx context.Context) bool { return stopped(ctx) || starts && c.run.retiring() }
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
	tasks, err := c.run.tasks()
	if err := failed(err, tasks == nil); err != nil {
		return nil, err
	}
	out, err := ask(bounded, tasks(caller, c.slot.Project))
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
func (r *Run) writes(ctx context.Context) bool {
	grant, err := r.grants.Current(ctx)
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

// Desktop are the owner's own operations as the desktop asks for them, over the
// same lifetime as the connector's. They ask no right, lease or publication of a
// slot.
type Desktop struct{ run *Run }

// Owner is nil where the run was composed without the owner's operations.
func (r *Run) Owner() *Desktop {
	if r == nil || r.owned == nil {
		return nil
	}
	return &Desktop{run: r}
}

// own runs one owner's call over the lifetime.
func own[Out any](r *Run, effect bool, ask func(ownedTasks) (Out, error)) (none Out, err error) {
	if !r.enter(effect, true) {
		return none, task.ErrUnavailable
	}
	defer r.leave(effect)
	owned, err := r.owned()
	if err := failed(err, owned == nil); err != nil {
		return none, err
	}
	out, err := ask(owned)
	if err != nil {
		return none, err
	}
	return out, nil
}

// The run of the handoff in one engine: the rights of its launch, the calls under
// way over every slot of it and from the owner, and the end of the lifetime that
// serves them.

const (
	// retireBudget is all that the end of the handoff takes. The run has two
	// seconds before it to shut the selected read and two after it to close the
	// read, and the desktop gives the whole of a retirement 16 s.
	retireBudget = 9 * time.Second
	// changeBudget is how long of that a change under way is waited for.
	changeBudget = 5 * time.Second
)

// tasks is one lifetime for the participants of its connectors.
type tasks func(capability.HandoffCaller, capability.ProjectAccess) calls

// calls are the operations for one of those participants.
type calls interface {
	Catalogue(context.Context, CatalogueQuery) (*CatalogueResult, error)
	List(context.Context, ListQuery) (*ListResult, error)
	Status(context.Context, StatusQuery) (*StatusResult, error)
	Result(context.Context, ResultQuery) (*ResultResult, error)
	Operation(context.Context, OperationQuery) (*OperationResult, error)
	Create(context.Context, CreateCommand) (*CreateResult, error)
	Message(context.Context, MessageCommand) (*MessageResult, error)
	Continue(context.Context, ContinueCommand) (*ContinueResult, error)
	Stop(context.Context, StopCommand) (*StopResult, error)
}

// ownedTasks are the operations of one lifetime for its owner.
type ownedTasks interface {
	List(context.Context) ([]OwnedRow, error)
	Release(context.Context, ReleaseCommand) (*ReleaseResult, error)
	Stop(context.Context, OwnerStop) (*StopResult, error)
}

// Rights select methods for this launch. The live slot authorizes each call.
type Rights struct{ See, Create, Control bool }

// RunDependencies are what one engine run composes the handoff from.
type RunDependencies struct {
	Rights Rights
	Grants capability.HandoffGrants
	// Open opens the lifetime on the first call and answers its ports.
	Open func() (Dependencies, error)
	// Ways are for the owner's own operations over the same lifetime, nil without
	// them.
	Ways   capability.HandoffOwners
	Budget capability.Budget
	Clock  clientport.Clock
	// WithDeadline is context.WithDeadline, injected because this layer may not
	// reach it.
	WithDeadline func(context.Context, time.Time) (context.Context, context.CancelFunc)
	// Retire ends the lifetime that was opened, if one was, and then asks join
	// whether every call has returned.
	Retire func(ctx context.Context, join func(context.Context) bool) error
}

// Run serves the handoff calls of one engine run. A nil one serves nothing and
// ends nothing.
type Run struct {
	rights Rights
	grants capability.HandoffGrants
	tasks  func() (tasks, error)
	owned  func() (ownedTasks, error)
	budget capability.Budget
	clock  clientport.Clock
	within func(context.Context, time.Time) (context.Context, context.CancelFunc)
	retire func(context.Context, func(context.Context) bool) error

	total, patience time.Duration

	// mu guards the calls under way.
	mu     gate
	closed bool
	// ownerCalled says that an owner's call was taken.
	ownerCalled bool
	// calls are all under way, changes those of them that may change something.
	calls, changes underWay
	wake           chan struct{}
	stopReading    context.CancelFunc

	settling once
	settled  bool          // every change ended within its wait
	left     time.Duration // what the wait left of total

	ending once
	told   error // what the one end of the handoff told
}

// NewRun is nil without the right to see and without the owner's operations.
func NewRun(d RunDependencies) *Run {
	if !d.Rights.See && d.Ways == nil || d.Grants == nil || d.Open == nil || d.Budget == nil || d.Clock == nil || d.WithDeadline == nil || d.Retire == nil {
		return nil
	}
	r := &Run{rights: d.Rights, grants: d.Grants, budget: d.Budget, clock: d.Clock, within: d.WithDeadline, retire: d.Retire,
		total: retireBudget, patience: changeBudget, mu: make(gate, 1), settling: once{gate: make(gate, 1)}, ending: once{gate: make(gate, 1)}}
	r.tasks = opened(func() (tasks, error) {
		parts, err := d.Open()
		if err != nil {
			return nil, err
		}
		// New refuses a lifetime that is not there, which patient would hide.
		if parts.Lifetime != nil {
			parts.Lifetime = patient{parts.Lifetime, d.Budget}
		}
		s, err := New(parts)
		if err != nil {
			return nil, err
		}
		s.watch = func() { r.watch(s) }
		s.watch()
		return func(caller capability.HandoffCaller, project capability.ProjectAccess) calls {
			bound := *s
			bound.project = project
			return For(&bound, caller)
		}, nil
	})
	if d.Ways != nil {
		r.owned = opened(func() (ownedTasks, error) {
			parts, err := d.Open()
			if err != nil {
				return nil, err
			}
			o, err := newOwner(parts, d.Ways)
			if err != nil {
				return nil, err
			}
			if s, err := New(parts); err == nil {
				r.watch(s)
			}
			return o, nil
		})
	}
	return r
}

// enter counts a call in, unless the end of the handoff began.
func (r *Run) enter(effect, owner bool) bool {
	r.mu.lock()
	defer r.mu.unlock()
	if r.closed {
		return false
	}
	r.ownerCalled = r.ownerCalled || owner
	r.calls.add()
	if effect {
		r.changes.add()
	}
	return true
}

func (r *Run) leave(effect bool) {
	r.mu.lock()
	defer r.mu.unlock()
	if effect {
		r.changes.done()
	}
	r.calls.done()
}

// failed is why an opening gives a call nothing to run on, nil where it does.
func failed(err error, missing bool) error {
	switch {
	case task.Unproved(err):
		// The journal may hold the change this call repeats.
		return task.ErrUnknown
	case err != nil || missing:
		return task.ErrUnavailable
	}
	return nil
}

// bounded keeps a change inside the deadline its caller fixed.
func (r *Run) bounded(ctx context.Context, millis string) (context.Context, context.CancelFunc, error) {
	bounded, cancel, err := r.budget.Effect(ctx, millis)
	if err != nil && !errors.Is(err, task.ErrInvalid) {
		err = task.ErrUnavailable
	}
	return bounded, cancel, err
}

// gate is a lock held by filling it.
type gate chan struct{}

func (g gate) lock()   { g <- struct{}{} }
func (g gate) unlock() { <-g }

// once runs the first of its callers. Every other waits for that one.
type once struct {
	gate gate
	done bool
}

func (o *once) do(run func()) {
	o.gate.lock()
	defer o.gate.unlock()
	if o.done {
		return
	}
	o.done = true
	run()
}

// opened runs open on the first call and answers every call the same. One that did
// not come back may have left anything.
func opened[T any](open func() (T, error)) func() (T, error) {
	var value T
	err, first := task.ErrUnknown, &once{gate: make(gate, 1)}
	return func() (T, error) {
		first.do(func() { value, err = open() })
		return value, err
	}
}

const maxMessage = 8192

// admission checks one kind of change against the task and the folder as they are
// now, behind the turnstile, and completes the effect. A refusal stores nothing
// of the change.
type admission func(context.Context, *capability.HandoffGrant, *capability.HandoffEffect) (capability.HandoffScope, error)

// change stores and sends an effect once per operation ID. A stored one, also of
// an earlier run, only answers. The errors are those of Create.
func (s *Service) change(ctx context.Context, caller capability.HandoffCaller, effect capability.HandoffEffect, admit admission) (none task.Receipt, err error) {
	if !task.ID(effect.OperationID) || effect.Action != task.Create && !task.ID(effect.DispatchID) ||
		effect.Action != task.Cancel && (!task.Text(effect.Message, maxMessage) || strings.TrimSpace(effect.Message) == "") {
		return none, task.ErrInvalid
	}
	if caller == nil {
		return none, task.ErrUnavailable
	}
	if err := caller(ctx); err != nil {
		return none, err
	}
	// Bind the project after the wait, under the same grant as dispatch.
	// The lifetime asks again before each provider write, including the turn
	// after a thread has already been created.
	var sending *capability.HandoffGrant
	release, err := s.d.Lifetime.Claim(effect.OperationID, func(ctx context.Context) error {
		if sending == nil {
			return task.ErrUnavailable
		}
		if allowed, err := s.checkProject(ctx, sending); err != nil || !allowed {
			return task.ErrUnavailable
		}
		if err := caller(ctx); err != nil {
			return err
		}
		if !s.d.Clock.Now().Before(sending.ExpiresAt) {
			return task.ErrUnavailable
		}
		return nil
	})
	if err != nil {
		return none, err
	}
	defer release()
	// Ask the journal before the grant. A stored change must never be
	// reported as unsent, even if the grant has since been withdrawn.
	stored, err := s.d.Journal.Lookup(ctx, effect.OperationID)
	if err != nil {
		return none, task.ErrUnknown // An unreadable journal is never an empty one.
	}
	var receipt task.Receipt
	var grant *capability.HandoffGrant
	if stored != nil {
		if grant, err = s.granted(ctx); err != nil {
			return none, task.ErrUnknown
		}
		receipt, err = s.replay(ctx, grant, stored, effect)
	} else {
		receipt, grant, err = s.launch(ctx, caller, effect, func(ctx context.Context, current *capability.HandoffGrant, effect *capability.HandoffEffect) (capability.HandoffScope, error) {
			sending = current
			return admit(ctx, current, effect)
		})
		// The turnstile is free. Even an unknown launch may have started.
		if s.watch != nil && grant != nil {
			s.watch()
		}
	}
	if err != nil {
		return none, err
	}
	// The intent is stored, so a withheld answer must not read as a refusal.
	if s.disclose(ctx, caller, grant) != nil {
		return none, task.ErrUnknown
	}
	return receipt, nil
}

// replay answers a stored operation over the reading client, which cannot send it
// again. An operation the grant does not show is neither run nor described.
func (s *Service) replay(ctx context.Context, grant *capability.HandoffGrant, stored *repo.Operation, effect capability.HandoffEffect) (receipt task.Receipt, err error) {
	i := stored.Intent
	if !grant.Control || !s.visible(grant, i.Binding, i.Parent, i.Admission) {
		return task.Receipt{}, task.ErrUnknown
	}
	if i.Action != effect.Action || i.TaskID != effect.TaskID || i.Action == task.Create && i.Binding.ProjectID != effect.Selection.ProjectID {
		return task.Receipt{}, task.ErrConflict
	}
	effect.Selection, effect.Expected = selected(i.Binding), i.Expected
	err = s.d.Lifetime.Read(ctx, scope(grant, i.Admission), func(ctx context.Context, turn capability.HandoffTurn, _ repo.SelectedJournal) error {
		receipt, err = turn.Apply(context.WithoutCancel(ctx), effect)
		return err
	})
	if err != nil && !errors.Is(err, task.ErrConflict) {
		// It is stored and may run. Why it cannot be told now is no refusal of it.
		return task.Receipt{}, task.ErrUnknown
	}
	return receipt, err
}

// launch checks and stores behind the turnstile, so what was checked still holds
// when the intent is stored. The grant is read again after the wait, and it is the
// one the answer is told under.
func (s *Service) launch(ctx context.Context, caller capability.HandoffCaller, effect capability.HandoffEffect, admit admission) (none task.Receipt, grant *capability.HandoffGrant, err error) {
	release, err := s.d.Lifetime.Hold(ctx)
	if err != nil {
		return none, nil, err
	}
	defer release()
	grant, err = s.enter(ctx, caller)
	if err != nil {
		return none, nil, err
	}
	if !grant.Control {
		return none, nil, task.ErrUnsupported
	}
	turn, err := admit(ctx, grant, &effect)
	if err != nil {
		return none, nil, err
	}
	receipt, err := s.d.Lifetime.Dispatch(ctx, turn, effect)
	return receipt, grant, err
}

// idle refuses while any task writes to the granted folder, or may. It counts
// tasks the grant does not show, of a Chat or another policy, too: two workers
// in one folder are worse than telling that there is one. Nothing else is told.
// The journal asks again when it stores the intent, for a Chat does not wait here.
func (s *Service) idle(ctx context.Context, grant *capability.HandoffGrant) error {
	stored, err := s.d.Journal.List(ctx)
	if err != nil {
		return task.ErrUnknown
	}
	folder := grant.Selection.Binding().Writer
	for _, found := range stored {
		t := found.Snapshot.Task
		if !t.Occupies(folder, found.Snapshot.Pending, found.ReleasedAt != 0) {
			continue
		}
		if found.Unstarted {
			if err := s.rejectUnstarted(ctx, found.Snapshot); err != nil {
				return task.ErrBusy
			}
			continue
		}
		if !s.visible(grant, t.Binding, t.Parent, t.Admission.Binding) {
			return task.ErrBusy
		}
		// It may have ended since anybody looked.
		if now, _, err := s.refresh(ctx, grant, &found.Snapshot); err != nil || now.Task.Occupies(folder, now.Pending, false) {
			return task.ErrBusy
		}
	}
	return nil
}

func selected(b task.Binding) task.Selection {
	return task.Selection{Provider: b.Provider, ProjectID: b.ProjectID, WorkspaceID: b.WorkspaceID, ModelAlias: b.ModelAlias, Effort: b.Effort}
}

// controls are the granted actions: none without the right to control.
func controls(grant *capability.HandoffGrant) task.Capabilities {
	if !grant.Control {
		return task.Capabilities{}
	}
	return grant.Capabilities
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

// now is what the granted actions come to for a task as it stands: only a stop
// while an outcome is unknown, no message after a restart or an unknown outcome,
// which both end the admission, and none for a task of a volume that was
// renumbered since: Codex is written to only under the binding the task was
// started with. A turn whose end was reported takes no stop, although Codex may
// still list it as running.
func (s *Service) now(ctx context.Context, grant *capability.HandoffGrant, found *repo.Snapshot) task.Capabilities {
	if !grant.Control || found.Task.Binding != grant.Selection.Binding() {
		return task.Capabilities{}
	}
	granted, settled := controls(grant), found.Pending == ""
	return task.Capabilities{
		Continue: settled && found.Task.Allows(task.Continue, granted),
		Message:  settled && found.Task.Allows(task.Message, granted) && s.d.Lifetime.Standing(ctx, scope(grant, found.Task.Admission.Binding).Turn),
		Cancel:   found.Task.Allows(task.Cancel, granted) && !s.reported(ctx, found.Task.DispatchID),
	}
}

// reported says that the journal has the end of a turn, or cannot say that it has
// not.
func (s *Service) reported(ctx context.Context, dispatchID string) bool {
	op, err := s.d.Journal.Lookup(ctx, dispatchID)
	return err != nil || op != nil && op.Events.Reported().Terminal()
}

// underWay counts calls under the gate of the run, so that whether one is under
// way is known at once and not when a waiting goroutine runs.
type underWay struct {
	count int
	empty chan struct{} // closed as the last of them returns
}

func (u *underWay) add() {
	if u.count == 0 {
		u.empty = make(chan struct{})
	}
	u.count++
}

func (u *underWay) done() {
	u.count--
	if u.count == 0 {
		close(u.empty)
	}
}

// drained is closed once none is under way, which it is already where none is.
// It is asked for once no more are taken.
func (u *underWay) drained() <-chan struct{} {
	if u.empty == nil {
		u.empty = make(chan struct{})
		close(u.empty)
	}
	return u.empty
}

// await is true once done is closed. One already closed wins over an ended ctx.
func await(ctx context.Context, done <-chan struct{}) bool {
	if closed(done) {
		return true
	}
	select {
	case <-done:
		return true
	case <-ctx.Done():
		return closed(done)
	}
}

func closed(done <-chan struct{}) bool {
	select {
	case <-done:
		return true
	default:
		return false
	}
}

// patient waits for its turn in the execution part of a call only: whoever is
// inside may wait for Codex and hear of no Stop of this caller's connector.
type patient struct {
	capability.HandoffLifetime
	budget capability.Budget
}

func (p patient) Hold(ctx context.Context) (func(), error) {
	execution, cancel := p.budget.Execution(ctx)
	defer cancel()
	return p.HandoffLifetime.Hold(execution)
}

// What the owner of the tasks does from the desktop, whatever anyone else is
// granted: see every task that no Chat turn started, and stop one. It asks no
// switch and no grant. A stop is the service's own, with the same proofs of the
// task and of Codex, sent over the owner's way.

// Owner serves the owner of one profile lifetime.
type Owner struct {
	d    Dependencies
	ways capability.HandoffOwners
}

// newOwner needs of d the Origin, Journal, Lifetime and Clock. Grants are never
// asked.
func newOwner(d Dependencies, ways capability.HandoffOwners) (*Owner, error) {
	if d.Origin == (codexdomain.ProfileOrigin{}) || d.Journal == nil || d.Lifetime == nil || d.Clock == nil || ways == nil {
		return nil, task.ErrUnavailable
	}
	return &Owner{d: d, ways: ways}, nil
}

// owns is visible without a grant.
func (o *Owner) owns(t task.Task) bool {
	return t.Parent == (task.Parent{}) && t.Admission.Binding.OwnerID == o.d.Origin.OwnerID
}

// owner is the desktop's own call: there is no slot or lease that could end.
func owner(context.Context) error { return nil }
