package admission

import (
	"context"
	"errors"
	"strings"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
)

func TestAdmitRefusesForeignTaskAndReplayIsOnlyARead(t *testing.T) {
	_, m := filesystemFixture(t)
	_, r, i, next := reservationOwner(t, m)
	writes := m.writes.Load()
	out, err := r.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
		Intent:   i,
		Revision: 0,
		Prepared: next,
	})
	if err != nil || out == nil || out.Claimed || m.writes.Load() != writes {
		t.Fatalf("replay wrote or claimed: %+v %v", out, err)
	}
	changed := i
	changed.Digest = "b" + i.Digest[1:]
	if _, err := r.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
		Intent:   changed,
		Revision: 0,
		Prepared: next,
	}); !errors.Is(err, domain.ErrConflict) {
		t.Fatal(err)
	}
	foreign := i
	foreign.TaskID = "other"
	if _, err := r.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
		Intent:   foreign,
		Revision: 0,
		Prepared: next,
	}); !errors.Is(err, domain.ErrIdentity) {
		t.Fatal(err)
	}
}

// A launch whose route closed while its intention was being written never
// reaches the provider: the write stays, the outcome is unknown.
func TestAdmitWithholdsALaunchWhoseRouteClosedDuringItsWrite(t *testing.T) {
	j, m := filesystemFixture(t)
	o, _ := New(m, "task", &taskrepo.Standing{})
	r, _ := o.Select(ownerSelection())
	i, next := filesystemCreate(t, task.Codex)
	m.publishing = r.Fence
	if out, err := r.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
		Intent:   i,
		Revision: 0,
		Prepared: next,
	}); out != nil || !errors.Is(err, domain.ErrUnknown) {
		t.Fatal("launch admitted over a closed route", out, err)
	}
	if op, err := j.FindOperation(filesystemCtx, i.OperationID); err != nil || op == nil || op.Settled {
		t.Fatal("pending intention", op, err)
	}
	reservationCurrent(t, r, false)
}

// busyJournal refuses the next launch for its folder. meanwhile runs inside that.
type busyJournal struct {
	repoport.AdmissionJournal
	busy      bool
	meanwhile func()
}

func (j *busyJournal) AdmitTask(ctx context.Context, p repoport.AdmitTaskParams) (*repoport.Admission, error) {
	if !j.busy {
		return j.AdmissionJournal.AdmitTask(ctx, p)
	}
	if j.meanwhile != nil {
		j.meanwhile()
	}
	return nil, domain.ErrBusy
}

// A launch refused for its folder was not stored, so the same turn may launch once the
// folder is free, unless it was fenced meanwhile. Until then it has no admission.
func TestALaunchRefusedForItsFolderSpendsNoEpoch(t *testing.T) {
	for name, fenced := range map[string]bool{
		"refused":          false,
		"fenced meanwhile": true,
	} {
		t.Run(name, func(t *testing.T) {
			j, m := filesystemFixture(t)
			store := &busyJournal{
				AdmissionJournal: j,
				busy:             true,
			}
			o, _ := New(store, "task", &taskrepo.Standing{})
			r, _ := o.Select(ownerSelection())
			if fenced {
				store.meanwhile = r.Fence
			}
			i, next := filesystemCreate(t, task.Codex)
			if out, err := r.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
				Intent:   i,
				Revision: 0,
				Prepared: next,
			}); out != nil || !errors.Is(err, domain.ErrBusy) || m.writes.Load() != 0 {
				t.Fatal(out, err)
			}
			reservationCurrent(t, r, false)
			if r.Sendable(task.Create) == nil {
				t.Fatal("a launch that was not stored may be sent")
			}
			store.busy = false
			out, err := r.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
				Intent:   i,
				Revision: 0,
				Prepared: next,
			})
			if (err == nil && out.Claimed) == fenced {
				t.Fatal("the next launch", out, err)
			}
			reservationCurrent(t, r, !fenced)
		})
	}
}

// The next turn of a task is refused for its folder and asked again: the same turn is
// taken, and until then the one before it stands.
func TestAContinueRefusedForItsFolderCanBeAskedAgain(t *testing.T) {
	j, _ := filesystemFixture(t)
	launched := filesystemLaunch(t, j, task.Codex)
	prepared := filesystemComplete(t, j)
	store := &busyJournal{
		AdmissionJournal: j,
		busy:             true,
	}
	o, _ := New(store, launched.ID(), &taskrepo.Standing{})
	scope := ownerSelection()
	scope.TaskEpoch, scope.TurnID = 2, "next-turn"
	r, err := o.Select(scope)
	if err != nil {
		t.Fatal(err)
	}
	before, err := r.FindTask(filesystemCtx, launched.ID())
	if err != nil {
		t.Fatal(err)
	}
	i, _ := filesystemCreate(t, task.Codex)
	i.OperationID, i.Action, i.Expected = "next", task.Continue, launched.Reference()
	i.Admission.TaskEpoch, i.Admission.TurnID = 2, "next-turn"
	prepared = revised(t, prepared, func(v *task.Stored) {
		v.Admission = task.ExecutionAdmission{
			Binding: i.Admission,
			State:   task.AdmissionActive,
		}
	})
	for range 2 {
		if out, err := r.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
			Intent:   i,
			Revision: before.Revision,
			Prepared: prepared,
		}); out != nil || !errors.Is(err, domain.ErrBusy) {
			t.Fatal(out, err)
		}
		reservationCurrent(t, r, false)
		if o.binding != launched.Admission().Binding {
			t.Fatal("the turn before was given up", o.binding)
		}
	}
	store.busy = false
	if out, err := r.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
		Intent:   i,
		Revision: before.Revision,
		Prepared: prepared,
	}); err != nil || !out.Claimed {
		t.Fatal("refused for good", out, err)
	}
	reservationCurrent(t, r, true)
}

// fullJournal has no room for a message. meanwhile runs inside that refusal.
type fullJournal struct {
	repoport.AdmissionJournal
	meanwhile func()
	refusal   error
}

func (j *fullJournal) AdmitTask(ctx context.Context, p repoport.AdmitTaskParams) (*repoport.Admission, error) {
	if p.Intent.Action != task.Message || j.refusal == nil {
		return j.AdmissionJournal.AdmitTask(ctx, p)
	}
	if j.meanwhile != nil {
		j.meanwhile()
	}
	return nil, j.refusal
}

// A message the journal has no room for costs the turn nothing. A fence that came
// meanwhile stands, and any other refusal closes the route as before.
func TestAMessageRefusedAsFullLeavesTheRouteAsItWas(t *testing.T) {
	for name, tc := range map[string]struct {
		refusal error
		fenced  bool
		current bool
	}{
		"full":                  {domain.ErrFull, false, true},
		"full and fenced since": {domain.ErrFull, true, false},
		"another refusal":       {domain.ErrUnavailable, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			j, _ := filesystemFixture(t)
			full := &fullJournal{AdmissionJournal: j}
			_, route, _ := executionOwner(t, full, new(executionSink))
			reservationCurrent(t, route, true)
			before, err := route.FindTask(filesystemCtx, "task")
			if err != nil {
				t.Fatal(err)
			}
			message := task.Intent{
				OperationID: "message",
				TaskID:      "task",
				Action:      task.Message,
				Digest:      strings.Repeat("b", 64),
				Binding:     before.Task.Binding(),
				Parent:      before.Task.Parent(),
				Expected:    before.Task.Reference(),
				Admission:   before.Task.Admission().Binding,
			}
			full.refusal = tc.refusal
			if tc.fenced {
				full.meanwhile = route.Fence
			}
			if out, err := route.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
				Intent:   message,
				Revision: before.Revision,
				Prepared: before.Task,
			}); out != nil || !errors.Is(err, tc.refusal) {
				t.Fatal(out, err)
			}
			reservationCurrent(t, route, tc.current)
			if (route.Sendable(task.Message) == nil) != tc.current {
				t.Fatal("sendable", route.Sendable(task.Message))
			}
			// Once there is room again the running turn takes a message.
			full.refusal = nil
			out, err := route.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
				Intent:   message,
				Revision: before.Revision,
				Prepared: before.Task,
			})
			if (err == nil && out.Claimed) != tc.current {
				t.Fatal("the next message", out, err)
			}
		})
	}
}

// blockingGrant parks the check of the binding after the intent was stored, the
// last wait between the durable intention and the provider call, until the test
// releases it.
type blockingGrant struct {
	filesystemAuthority
	stored  func() bool
	parked  bool
	entered chan struct{}
	release chan struct{}
}

func (a *blockingGrant) Recheck(context.Context, task.Binding) error {
	if !a.parked && a.stored() {
		a.parked = true
		close(a.entered)
		<-a.release
	}
	return nil
}

func TestNoSendWhenTheRouteBreaksDuringTheLastRecheck(t *testing.T) {
	breaks := map[string]func(*testing.T, *taskrepo.Filesystem, *disk, *Route){
		// Another reader of the shared journal meets the damage; this route never does.
		"unreadable": func(_ *testing.T, j *taskrepo.Filesystem, m *disk, _ *Route) {
			m.damage([]byte("{"))
			_, _ = j.FindTask(filesystemCtx, "other")
		},
		"publication-uncertain": func(_ *testing.T, j *taskrepo.Filesystem, m *disk, _ *Route) {
			m.doubt()
			_, _ = j.FindTask(filesystemCtx, "task")
		},
		"fenced": func(_ *testing.T, _ *taskrepo.Filesystem, _ *disk, r *Route) { r.Fence() },
	}
	for name, cut := range breaks {
		t.Run(name, func(t *testing.T) {
			j, m := filesystemFixture(t)
			o, _ := New(m, "task", &taskrepo.Standing{})
			r, _ := o.Select(ownerSelection())
			authority := &blockingGrant{
				filesystemAuthority: filesystemAuthority{filesystemBinding(task.Codex)},
				stored:              func() bool { return m.writes.Load() > 0 },
				entered:             make(chan struct{}),
				release:             make(chan struct{}),
			}
			sent := 0
			provider := countingProvider{filesystemProvider{filesystemReference(task.Codex, "create")}, &sent}
			service := turnOver(t, r, authority, provider)
			type answer struct {
				out task.Receipt
				err error
			}
			done := make(chan answer, 1)
			go func() {
				out, err := service.Apply(filesystemCtx, createEffect("send once"))
				done <- answer{out, err}
			}()
			select {
			case <-authority.entered:
			case got := <-done:
				t.Fatal("last recheck not reached", got.out, got.err)
			}
			cut(t, j, m, r)
			close(authority.release)
			got := <-done
			if sent != 0 {
				t.Fatal("provider reached over a broken route", sent)
			}
			// What the journal can still record is settled as not sent; over a
			// journal that cannot, the durable intention stays unknown.
			settled := name == "fenced"
			want := task.Receipt{State: task.Uncertain}
			if settled {
				want = task.Receipt{
					State: task.Rejected,
					Code:  task.NotSent,
				}
			}
			if got.err != nil || got.out != want {
				t.Fatal("outcome", got.out, got.err)
			}
			// Nor may native authority stay positive over such a route.
			reservationCurrent(t, r, false)
			m.heal()
			if op, err := j.FindOperation(filesystemCtx, "create"); err != nil || op == nil || op.Settled != settled {
				t.Fatal("intention", op, err)
			}
		})
	}
}

// endingGrant runs its hook at the check of the binding after the intent was
// stored, the last one that an effect waits for.
type endingGrant struct {
	filesystemAuthority
	stored func() bool
	hook   func()
}

func (a *endingGrant) Recheck(context.Context, task.Binding) error {
	if a.hook != nil && a.stored() {
		hook := a.hook
		a.hook = nil
		hook()
	}
	return nil
}

// Nobody asks for the outcome of a handed off task but its journal: what is known
// not to be sent is stored so, and holds neither the task nor its folder.
func TestAnEffectWithoutAParentThatIsNotSentIsSettled(t *testing.T) {
	refused := task.Receipt{
		State: task.Rejected,
		Code:  task.NotSent,
	}
	for name, tc := range map[string]struct {
		cut     func(*taskrepo.Filesystem, *disk, *Route)
		settled bool
	}{
		"fenced": {func(_ *taskrepo.Filesystem, _ *disk, r *Route) { r.Fence() }, true},
		// A journal that cannot tell keeps the intention.
		"journal uncertain": {func(j *taskrepo.Filesystem, m *disk, _ *Route) {
			m.doubt()
			_, _ = j.FindTask(filesystemCtx, "task")
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			j, m := filesystemFixture(t)
			o, _ := New(m, "task", &taskrepo.Standing{})
			r, _ := o.Select(ownerSelection())
			authority := &endingGrant{
				filesystemAuthority: filesystemAuthority{filesystemBinding(task.Codex)},
				stored:              func() bool { return m.writes.Load() > 0 },
			}
			authority.hook = func() { tc.cut(j, m, r) }
			sent := 0
			provider := countingProvider{filesystemProvider{filesystemReference(task.Codex, "create")}, &sent}
			service := turnOver(t, r, authority, provider)
			out, err := service.Apply(filesystemCtx, createEffect("send once"))
			if err != nil || sent != 0 || (out == refused) != tc.settled || !tc.settled && out.State != task.Uncertain {
				t.Fatal(out, err, sent)
			}
			op, err := j.FindOperation(filesystemCtx, "create")
			if err != nil || op == nil || op.Settled != tc.settled {
				t.Fatal(op, err)
			}
			before, err := j.FindTask(filesystemCtx, "task")
			if err != nil || (before.Pending == "") != tc.settled || (before.Task.Lifecycle() == task.Refused) != tc.settled {
				t.Fatal(before, err)
			}
			reservationCurrent(t, r, false)
			if !tc.settled {
				return
			}
			// The folder is free for the next one.
			i, next := filesystemCreate(t, task.Codex)
			i.OperationID, i.TaskID, i.Admission.TaskID, i.Parent = "second", "second", "second", task.Parent{}
			next = revised(t, next, func(v *task.Stored) { v.ID, v.Admission.Binding, v.Parent = i.TaskID, i.Admission, i.Parent })
			if admitted, err := j.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
				Intent:   i,
				Revision: 0,
				Prepared: next,
			}); err != nil || !admitted.Claimed {
				t.Fatal("the folder is held", err)
			}
		})
	}
}

// steerable can do with a turn all that a handed off task asks for.
type steerable struct {
	countingProvider
}

func (steerable) Supports(context.Context, task.Binding) (task.Capabilities, error) {
	return task.Capabilities{
		Create:   true,
		Continue: true,
		Message:  true,
		Cancel:   true,
	}, nil
}

func (p steerable) DispatchObserved(ctx context.Context, input clientport.DispatchObservedParams) (task.Receipt, error) {
	d, progress, event := input.Dispatch, input.Progress, input.Record

	if d.Intent.Action != task.Cancel {
		return p.countingProvider.DispatchObserved(ctx, clientport.DispatchObservedParams{
			Dispatch: d,
			Progress: progress,
			Record:   event,
		})
	}
	return task.Receipt{
		State:           task.Known,
		Reference:       d.Intent.Expected,
		Lifecycle:       task.Running,
		CancelRequested: true,
	}, nil
}

// The route closed while the intent was being written. It is stored and will never be
// sent, and pending it would hold a turn or a folder that no look at Codex frees.
func TestAnEffectWithoutAParentWhoseRouteClosedDuringItsWriteIsSettled(t *testing.T) {
	for action, after := range map[task.Action]task.Lifecycle{
		task.Create:   task.Refused,
		task.Message:  task.Running,
		task.Continue: task.Completed,
	} {
		t.Run(string(action), func(t *testing.T) {
			j, m := filesystemFixture(t)
			o, _ := New(m, "task", &taskrepo.Standing{})
			sent, want := 0, 0
			provider := steerable{countingProvider{filesystemProvider{filesystemReference(task.Codex, "create")}, &sent}}
			open := func(epoch uint64) (*Route, capabilityport.HandoffTurn) {
				scope := ownerSelection()
				if scope.TaskEpoch = epoch; epoch > 1 {
					scope.TurnID = "next-turn"
				}
				r, err := o.Select(scope)
				if err != nil {
					t.Fatal(err)
				}
				s := turnOver(t, r, filesystemAuthority{filesystemBinding(task.Codex)}, provider)
				return r, s
			}
			r, s := open(1)
			create := func() (task.Receipt, error) { return s.Apply(filesystemCtx, createEffect("send once")) }
			operation, apply := "create", create
			if action != task.Create {
				operation, want = "next", 1
				if receipt, err := create(); err != nil || receipt.State != task.Known {
					t.Fatal(receipt, err)
				}
			}
			switch action {
			case task.Message:
				apply = func() (task.Receipt, error) {
					return s.Apply(filesystemCtx, capabilityport.HandoffEffect{
						Action:      task.Message,
						OperationID: operation,
						TaskID:      "task",
						Message:     "steer",
						DispatchID:  "create",
					})
				}
			case task.Continue:
				if seen, err := observed(filesystemCtx, r, provider, "task"); err != nil || seen.Lifecycle() != task.Completed {
					t.Fatal(seen, err)
				}
				r, s = open(2)
				apply = func() (task.Receipt, error) {
					return s.Apply(filesystemCtx, capabilityport.HandoffEffect{
						Action:      task.Continue,
						OperationID: operation,
						TaskID:      "task",
						Message:     "go on",
						DispatchID:  "create",
					})
				}
			}
			m.publishing = r.Fence
			if receipt, err := apply(); err != nil || receipt != (task.Receipt{
				State: task.Rejected,
				Code:  task.NotSent,
			}) || sent != want {
				t.Fatal(receipt, err, sent)
			}
			if op, err := j.FindOperation(filesystemCtx, operation); err != nil || op == nil || !op.Settled {
				t.Fatal(op, err)
			}
			now, err := j.FindTask(filesystemCtx, "task")
			if err != nil || now.Pending != "" || now.Task.Lifecycle() != after {
				t.Fatal(now, err)
			}
			reservationCurrent(t, r, false)
			if action != task.Message {
				return
			}
			// The turn runs on without its control: it takes no message, and a stop.
			if out, err := s.Apply(filesystemCtx, capabilityport.HandoffEffect{
				Action:      task.Message,
				OperationID: "again",
				TaskID:      "task",
				Message:     "steer",
				DispatchID:  "create",
			}); err == nil || sent != want {
				t.Fatal("a message over a closed route", out, sent)
			}
			out, err := s.Apply(filesystemCtx, capabilityport.HandoffEffect{
				Action:      task.Cancel,
				OperationID: "stop",
				TaskID:      "task",
				DispatchID:  "create",
				Expected:    now.Task.Reference(),
			})
			if err != nil || out.State != task.Known || !out.CancelRequested {
				t.Fatal("the turn cannot be stopped", out, err)
			}
		})
	}
}

type cancellingProvider struct {
	filesystemProvider
	cancels *int
}

func (cancellingProvider) Supports(context.Context, task.Binding) (task.Capabilities, error) {
	return task.Capabilities{
		Create: true,
		Cancel: true,
	}, nil
}

func (p cancellingProvider) DispatchObserved(ctx context.Context, input clientport.DispatchObservedParams) (task.Receipt, error) {
	d, progress, event := input.Dispatch, input.Progress, input.Record

	if d.Intent.Action != task.Cancel {
		return p.filesystemProvider.DispatchObserved(ctx, clientport.DispatchObservedParams{
			Dispatch: d,
			Progress: progress,
			Record:   event,
		})
	}
	*p.cancels++
	return task.Receipt{
		State:           task.Known,
		Reference:       d.Intent.Expected,
		Lifecycle:       task.Running,
		CancelRequested: true,
	}, nil
}

// cancelWait runs one hook at the check of the binding that follows the durable
// cancellation, the third of a control call.
type cancelWait struct {
	filesystemAuthority
	checks int
	hook   func()
}

func (a *cancelWait) Recheck(context.Context, task.Binding) error {
	if a.checks++; a.checks == 3 && a.hook != nil {
		a.hook()
	}
	return nil
}

// An admitted cancellation is the one effect its own route's fence, or the
// revocation that its own admission stores, must not withhold: withheld, the
// provider keeps running under an intention that stays pending for good. A
// journal that cannot record it still does.
func TestAdmittedCancellationIsSentOverAWithdrawnRoute(t *testing.T) {
	type rig struct {
		j *taskrepo.Filesystem
		m *disk
		r *Route
		s capabilityport.HandoffTurn
		a *cancelWait
	}
	for name, c := range map[string]struct {
		before func(*testing.T, rig)
		during func(*testing.T, rig)
		sent   bool
	}{
		"expired-status-read": {
			before: func(t *testing.T, x rig) {
				expired, cancel := context.WithCancel(filesystemCtx)
				cancel()
				if _, err := observed(expired, x.r, filesystemProvider{filesystemReference(task.Codex, "create")}, "task"); err == nil {
					t.Error("expired read answered")
				}
				if err := x.r.WithCurrent(filesystemCtx, func(*task.CurrentBinding) error { return nil }); !errors.Is(err, domain.ErrUnavailable) {
					t.Error("expired read did not fence the route", err)
				}
			},
			sent: true,
		},
		"fenced-during-the-write": {before: func(_ *testing.T, x rig) { x.m.publishing = x.r.Fence }, sent: true},
		"fenced-during-the-wait":  {during: func(_ *testing.T, x rig) { x.r.Fence() }, sent: true},
		"journal-fenced-during-the-wait": {during: func(_ *testing.T, x rig) {
			x.m.doubt()
			_, _ = x.j.FindTask(filesystemCtx, "task")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			j, m := filesystemFixture(t)
			o, _ := New(m, "task", &taskrepo.Standing{})
			r, _ := o.Select(ownerSelection())
			authority := &cancelWait{filesystemAuthority: filesystemAuthority{filesystemBinding(task.Codex)}}
			cancels := 0
			provider := cancellingProvider{filesystemProvider{filesystemReference(task.Codex, "create")}, &cancels}
			service := turnOver(t, r, authority, provider)
			if _, err := service.Apply(filesystemCtx, createEffect("keep running")); err != nil {
				t.Fatal(err)
			}
			x := rig{j, m, r, service, authority}
			if c.before != nil {
				c.before(t, x)
			}
			authority.checks = 0
			if c.during != nil {
				authority.hook = func() { c.during(t, x) }
			}
			out, err := service.Apply(filesystemCtx, capabilityport.HandoffEffect{
				Action:      task.Cancel,
				OperationID: "cancel",
				TaskID:      "task",
				DispatchID:  "create",
				Expected:    filesystemReference(task.Codex, "create"),
			})
			if err != nil {
				t.Fatal(err)
			}
			op, err := j.FindOperation(filesystemCtx, "cancel")
			if err != nil || op == nil {
				t.Fatal(op, err)
			}
			if !c.sent {
				if cancels != 0 || out != (task.Receipt{State: task.Uncertain}) || op.Settled {
					t.Fatal("cancellation sent over a journal that cannot record it", cancels, out, op.Settled)
				}
				return
			}
			snapshot, err := j.FindTask(filesystemCtx, "task")
			if cancels != 1 || out.State != task.Known || !out.CancelRequested || !op.Settled || err != nil || snapshot.Pending != "" {
				t.Fatal("cancellation withheld", cancels, out, op.Settled, err)
			}
		})
	}
}
