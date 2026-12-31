package task

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	tasksvc "github.com/legrch/farol/apps/engine/modules/task/app/services/task"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	providerclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/provider"
	"github.com/legrch/farol/apps/engine/modules/task/infra/intent"
)

func ownerSelection() task.CurrentBinding {
	return task.CurrentBinding{OwnerID: "owner", SessionID: "authority-session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "farol-turn"}
}

func reservationOwner(t *testing.T, store repo.AdmissionJournal) (*Owner, *Route, task.Intent, task.Task) {
	t.Helper()
	i, next := filesystemCreate(task.Claude)
	o, err := New(store, i.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	b := i.Admission
	r, err := o.Select(task.CurrentBinding{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID})
	if err != nil {
		t.Fatal(err)
	}
	out, err := r.Admit(filesystemCtx, i, 0, next)
	if err != nil || out == nil || !out.Claimed {
		t.Fatalf("admit: %+v %v", out, err)
	}
	return o, r, i, next
}
func reservationCurrent(t *testing.T, route *Route, want bool) {
	t.Helper()
	current := false
	err := route.WithCurrent(filesystemCtx, func(b *task.CurrentBinding) error { current = b != nil; return nil })
	if current != want || want && err != nil {
		t.Fatalf("current=%v want=%v err=%v", current, want, err)
	}
}

func TestNewOwnerRefusesMissingStoreAndInvalidTaskID(t *testing.T) {
	j, _ := filesystemFixture(t)
	if _, err := New(nil, "task"); !errors.Is(err, task.ErrUnavailable) {
		t.Fatal(err)
	}
	if _, err := New(j, ""); !errors.Is(err, task.ErrInvalid) {
		t.Fatal(err)
	}
}

func TestSelectBindsTheOwnersTaskAndRoundTripsSelection(t *testing.T) {
	j, _ := filesystemFixture(t)
	o, _ := New(j, "task")
	foreign := ownerSelection()
	foreign.TaskID = "other"
	if r, err := o.Select(foreign); r != nil || !errors.Is(err, task.ErrIdentity) {
		t.Fatal(r, err)
	}
	var nilOwner *Owner
	if _, err := nilOwner.Select(ownerSelection()); !errors.Is(err, task.ErrIdentity) {
		t.Fatal(err)
	}
	r, err := o.Select(ownerSelection())
	if err != nil || r.Selection() != ownerSelection() {
		t.Fatal(r, err)
	}
}

func TestWithCurrentIsNilBeforeAdmissionAndFenceClosesIt(t *testing.T) {
	j, _ := filesystemFixture(t)
	o, _ := New(j, "task")
	r, _ := o.Select(ownerSelection())
	reservationCurrent(t, r, false)
	i, next := filesystemCreate(task.Codex)
	if out, err := r.Admit(filesystemCtx, i, 0, next); err != nil || !out.Claimed {
		t.Fatal(out, err)
	}
	reservationCurrent(t, r, true)
	r.Fence()
	if err := r.WithCurrent(filesystemCtx, func(*task.CurrentBinding) error { return nil }); !errors.Is(err, task.ErrUnavailable) {
		t.Fatal("fenced route still readable", err)
	}
	if err := r.WithCurrent(filesystemCtx, nil); !errors.Is(err, task.ErrUnavailable) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(filesystemCtx)
	cancel()
	if err := r.WithCurrent(ctx, func(*task.CurrentBinding) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestAnotherBindingCannotFenceTheActiveRoute(t *testing.T) {
	j, _ := filesystemFixture(t)
	o, active, _, _ := reservationOwner(t, j)
	newer := ownerSelection()
	newer.TaskEpoch = 2
	other, err := o.Select(newer)
	if err != nil {
		t.Fatal(err)
	}
	other.Fence() // a different binding is a no-op on the shared gate
	reservationCurrent(t, active, true)
	active.Fence()
	reservationCurrent(t, active, false)
}

// One journal serves several tasks. When another task's operation leaves it
// uncertain, an already admitted route stops answering positively at once, by the
// journal's flag alone.
func TestWithCurrentRefusesOnceAnotherTaskFencedTheSharedJournal(t *testing.T) {
	for name, fail := range map[string]func(*testing.T, *Filesystem, *filesystemMemory, *Route){
		"unreadable": func(_ *testing.T, _ *Filesystem, m *filesystemMemory, other *Route) {
			m.data = []byte("{")
			_, _ = other.Lookup(filesystemCtx, "missing")
		},
		"uncertain": func(_ *testing.T, _ *Filesystem, m *filesystemMemory, other *Route) {
			m.uncertain = true
			_, _ = other.Lookup(filesystemCtx, "missing")
		},
		"closed": func(t *testing.T, j *Filesystem, _ *filesystemMemory, _ *Route) {
			if err := j.Close(); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			j, m := filesystemFixture(t)
			_, active, _, _ := reservationOwner(t, j)
			reservationCurrent(t, active, true)
			selection := ownerSelection()
			selection.TaskID = "other"
			o, err := New(j, "other")
			if err != nil {
				t.Fatal(err)
			}
			other, err := o.Select(selection)
			if err != nil {
				t.Fatal(err)
			}
			fail(t, j, m, other)
			if !j.Fenced() {
				t.Fatal("the shared journal is not fenced")
			}
			reads, called := m.reads, false
			err = active.WithCurrent(filesystemCtx, func(*task.CurrentBinding) error { called = true; return nil })
			if err != task.ErrUnavailable || called || m.reads != reads {
				t.Fatal("an uncertain journal still admits", err, called, m.reads-reads)
			}
		})
	}
}

// blockingParent parks the last parent recheck of a Create, the one between the
// durable intention and the provider call, until the test releases it.
type blockingParent struct {
	filesystemAuthority
	checks           int
	entered, release chan struct{}
}

func (a *blockingParent) RecheckParent(context.Context, task.Parent) error {
	a.checks++
	if a.checks == 3 {
		close(a.entered)
		<-a.release
	}
	return nil
}

type countingProvider struct {
	filesystemProvider
	sent *int
}

func (p countingProvider) DispatchObserved(ctx context.Context, d client.Dispatch, progress func(task.Reference) error, event func(context.Context, task.ExecutionEvent) error) (task.Receipt, error) {
	*p.sent++
	return p.filesystemProvider.DispatchObserved(ctx, d, progress, event)
}

func TestNoSendWhenTheRouteBreaksDuringTheParentRecheck(t *testing.T) {
	breaks := map[string]func(*testing.T, *Filesystem, *filesystemMemory, *Route){
		// Another reader of the shared journal meets the damage; this route never does.
		"unreadable": func(_ *testing.T, j *Filesystem, m *filesystemMemory, _ *Route) {
			m.unreadable = true
			_, _ = j.Read(filesystemCtx, "other")
		},
		"publication-uncertain": func(_ *testing.T, j *Filesystem, m *filesystemMemory, _ *Route) {
			m.uncertain = true
			_, _ = j.Read(filesystemCtx, "task")
		},
		"fenced": func(_ *testing.T, _ *Filesystem, _ *filesystemMemory, r *Route) { r.Fence() },
		"revoked": func(t *testing.T, _ *Filesystem, _ *filesystemMemory, r *Route) {
			if err := r.Revoke(filesystemCtx); err != nil {
				t.Error(err)
			}
		},
	}
	for name, cut := range breaks {
		t.Run(name, func(t *testing.T) {
			j, m := filesystemFixture(t)
			o, _ := New(j, "task")
			r, _ := o.Select(ownerSelection())
			authority := &blockingParent{filesystemAuthority: filesystemAuthority{filesystemBinding(task.Codex)}, entered: make(chan struct{}), release: make(chan struct{})}
			sent := 0
			providers := map[task.Provider]client.Provider{task.Codex: countingProvider{filesystemProvider{filesystemReference(task.Codex, "create")}, &sent}}
			service, err := tasksvc.NewOwned(r, authority, providers, intent.Fingerprint, providerclient.NewProgress)
			if err != nil {
				t.Fatal(err)
			}
			type answer struct {
				out *tasksvc.CreateResult
				err error
			}
			done := make(chan answer, 1)
			go func() {
				out, err := service.Create(filesystemCtx, tasksvc.CreateCommand{OperationID: "create", TaskID: "task", Message: "send once",
					Selection: task.Selection{Provider: task.Codex, ProjectID: "project", WorkspaceID: "writer", ModelAlias: "selected", Effort: "high"},
					Parent:    task.Parent{ThreadID: "parent", TurnID: "turn"}})
				done <- answer{out, err}
			}()
			select {
			case <-authority.entered:
			case got := <-done:
				t.Fatal("parent recheck not reached", got.out, got.err)
			}
			cut(t, j, m, r)
			close(authority.release)
			got := <-done
			if sent != 0 {
				t.Fatal("provider reached over a broken route", sent)
			}
			// The intention is durable, so this is never reported as refused.
			if got.err != nil || got.out == nil || got.out.Receipt != (task.Receipt{State: task.Uncertain}) {
				t.Fatal("outcome", got.out, got.err)
			}
			// Nor may native authority stay positive over such a route.
			reservationCurrent(t, r, false)
			m.unreadable = false
			if op, err := j.Lookup(filesystemCtx, "create"); err != nil || op == nil || op.Settled {
				t.Fatal("pending intention settled", op, err)
			}
		})
	}
}

// endingGrant runs its hook at the check of the binding after the intent was
// stored, the last one that a task without a parent waits for.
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
	refused := task.Receipt{State: task.Rejected, Code: task.NotSent}
	for name, tc := range map[string]struct {
		cut     func(*Filesystem, *filesystemMemory, *Route, context.CancelFunc)
		settled bool
	}{
		"fenced": {func(_ *Filesystem, _ *filesystemMemory, r *Route, _ context.CancelFunc) { r.Fence() }, true},
		"caller gone": {func(_ *Filesystem, _ *filesystemMemory, _ *Route, gone context.CancelFunc) {
			gone()
		}, true},
		// A journal that cannot tell keeps the intention.
		"journal uncertain": {func(j *Filesystem, m *filesystemMemory, _ *Route, _ context.CancelFunc) {
			m.uncertain = true
			_, _ = j.Read(filesystemCtx, "task")
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			j, m := filesystemFixture(t)
			o, _ := New(j, "task")
			r, _ := o.Select(ownerSelection())
			ctx, gone := context.WithCancel(filesystemCtx)
			defer gone()
			authority := &endingGrant{filesystemAuthority: filesystemAuthority{filesystemBinding(task.Codex)}, stored: func() bool { return m.writes > 0 }}
			authority.hook = func() { tc.cut(j, m, r, gone) }
			sent := 0
			providers := map[task.Provider]client.Provider{task.Codex: countingProvider{filesystemProvider{filesystemReference(task.Codex, "create")}, &sent}}
			service, err := tasksvc.NewOwned(r, authority, providers, intent.Fingerprint, providerclient.NewProgress)
			if err != nil {
				t.Fatal(err)
			}
			out, err := service.Create(ctx, tasksvc.CreateCommand{OperationID: "create", TaskID: "task", Message: "send once",
				Selection: task.Selection{Provider: task.Codex, ProjectID: "project", WorkspaceID: "writer", ModelAlias: "selected", Effort: "high"}})
			if err != nil || sent != 0 || (out.Receipt == refused) != tc.settled || !tc.settled && out.Receipt.State != task.Uncertain {
				t.Fatal(out, err, sent)
			}
			op, err := j.Lookup(filesystemCtx, "create")
			if err != nil || op == nil || op.Settled != tc.settled {
				t.Fatal(op, err)
			}
			before, err := j.Read(filesystemCtx, "task")
			if err != nil || (before.Pending == "") != tc.settled || (before.Task.Lifecycle == task.Refused) != tc.settled {
				t.Fatal(before, err)
			}
			reservationCurrent(t, r, false)
			if !tc.settled {
				return
			}
			// The folder is free for the next one.
			i, next := filesystemCreate(task.Codex)
			i.OperationID, i.TaskID, i.Admission.TaskID, i.Parent = "second", "second", "second", task.Parent{}
			next.ID, next.Admission.Binding, next.Parent = i.TaskID, i.Admission, i.Parent
			if admitted, err := j.Admit(filesystemCtx, i, 0, next); err != nil || !admitted.Claimed {
				t.Fatal("the folder is held", err)
			}
		})
	}
}

// steerable can do with a turn all that a handed off task asks for.
type steerable struct{ countingProvider }

func (steerable) Supports(context.Context, task.Binding) (task.Capabilities, error) {
	return task.Capabilities{Create: true, Continue: true, Message: true, Cancel: true}, nil
}
func (p steerable) DispatchObserved(ctx context.Context, d client.Dispatch, progress func(task.Reference) error, event func(context.Context, task.ExecutionEvent) error) (task.Receipt, error) {
	if d.Intent.Action != task.Cancel {
		return p.countingProvider.DispatchObserved(ctx, d, progress, event)
	}
	return task.Receipt{State: task.Known, Reference: d.Intent.Expected, Lifecycle: task.Running, CancelRequested: true}, nil
}

// The route closed while the intent was being written. It is stored and will never be
// sent, and pending it would hold a turn or a folder that no look at Codex frees.
func TestAnEffectWithoutAParentWhoseRouteClosedDuringItsWriteIsSettled(t *testing.T) {
	for action, after := range map[task.Action]task.Lifecycle{task.Create: task.Refused, task.Message: task.Running, task.Continue: task.Completed} {
		t.Run(string(action), func(t *testing.T) {
			j, m := filesystemFixture(t)
			o, _ := New(j, "task")
			sent, want := 0, 0
			providers := map[task.Provider]client.Provider{task.Codex: steerable{countingProvider{filesystemProvider{filesystemReference(task.Codex, "create")}, &sent}}}
			open := func(epoch uint64) (*Route, *tasksvc.Service) {
				scope := ownerSelection()
				if scope.TaskEpoch = epoch; epoch > 1 {
					scope.TurnID = "next-turn"
				}
				r, err := o.Select(scope)
				if err != nil {
					t.Fatal(err)
				}
				s, err := tasksvc.NewOwned(r, filesystemAuthority{filesystemBinding(task.Codex)}, providers, intent.Fingerprint, providerclient.NewProgress)
				if err != nil {
					t.Fatal(err)
				}
				return r, s
			}
			r, s := open(1)
			create := func() (task.Receipt, error) {
				out, err := s.Create(filesystemCtx, tasksvc.CreateCommand{OperationID: "create", TaskID: "task", Message: "send once",
					Selection: task.Selection{Provider: task.Codex, ProjectID: "project", WorkspaceID: "writer", ModelAlias: "selected", Effort: "high"}})
				if err != nil {
					return task.Receipt{}, err
				}
				return out.Receipt, nil
			}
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
					out, err := s.MessageExact(filesystemCtx, tasksvc.MessageExactCommand{OperationID: operation, TaskID: "task", Message: "steer", ExpectedDispatchID: "create"})
					if err != nil {
						return task.Receipt{}, err
					}
					return out.Receipt, nil
				}
			case task.Continue:
				if seen, err := observed(filesystemCtx, r, providers[task.Codex], "task"); err != nil || seen.Lifecycle != task.Completed {
					t.Fatal(seen, err)
				}
				r, s = open(2)
				apply = func() (task.Receipt, error) {
					out, err := s.ContinueExact(filesystemCtx, tasksvc.ContinueExactCommand{OperationID: operation, TaskID: "task", Message: "go on", ExpectedDispatchID: "create"})
					if err != nil {
						return task.Receipt{}, err
					}
					return out.Receipt, nil
				}
			}
			m.publishing = r.Fence
			if receipt, err := apply(); err != nil || receipt != (task.Receipt{State: task.Rejected, Code: task.NotSent}) || sent != want {
				t.Fatal(receipt, err, sent)
			}
			if op, err := j.Lookup(filesystemCtx, operation); err != nil || op == nil || !op.Settled {
				t.Fatal(op, err)
			}
			now, err := j.Read(filesystemCtx, "task")
			if err != nil || now.Pending != "" || now.Task.Lifecycle != after {
				t.Fatal(now, err)
			}
			reservationCurrent(t, r, false)
			if action != task.Message {
				return
			}
			// The turn runs on without its control: it takes no message, and a stop.
			if out, err := s.MessageExact(filesystemCtx, tasksvc.MessageExactCommand{OperationID: "again", TaskID: "task", Message: "steer", ExpectedDispatchID: "create"}); err == nil || sent != want {
				t.Fatal("a message over a closed route", out, sent)
			}
			out, err := s.CancelExact(filesystemCtx, tasksvc.CancelExactCommand{OperationID: "stop", TaskID: "task", ExpectedDispatchID: "create", ExpectedReference: now.Task.Reference})
			if err != nil || out.Receipt.State != task.Known || !out.Receipt.CancelRequested {
				t.Fatal("the turn cannot be stopped", out, err)
			}
		})
	}
}

func TestSendableRefusesOnlyWhatCannotBeUndone(t *testing.T) {
	admitted := func(t *testing.T) (*Filesystem, *filesystemMemory, *Owner, *Route) {
		j, m := filesystemFixture(t)
		o, _ := New(j, "task")
		r, _ := o.Select(ownerSelection())
		i, next := filesystemCreate(task.Codex)
		if out, err := r.Admit(filesystemCtx, i, 0, next); err != nil || !out.Claimed {
			t.Fatal(out, err)
		}
		return j, m, o, r
	}
	newer := func(t *testing.T, o *Owner) *Route {
		b := ownerSelection()
		b.TaskEpoch = 2
		r, err := o.Select(b)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	want := func(t *testing.T, r *Route, create, cancel error) {
		t.Helper()
		if got := r.Sendable(task.Create); got != create {
			t.Fatal("create", got, "want", create)
		}
		// A delivery outlives the closed admission exactly as a cancellation does.
		for _, action := range []task.Action{task.Cancel, task.Deliver} {
			if got := r.Sendable(action); got != cancel {
				t.Fatal(action, got, "want", cancel)
			}
		}
	}
	t.Run("admitted", func(t *testing.T) {
		_, _, o, r := admitted(t)
		want(t, r, nil, nil)
		// Another turn's address is not the admitted one.
		want(t, newer(t, o), task.ErrUnavailable, task.ErrUnavailable)
	})
	t.Run("write-in-flight", func(t *testing.T) {
		_, _, _, r := admitted(t)
		if _, err := r.begin(false, false, false); err != nil {
			t.Fatal(err)
		}
		want(t, r, nil, nil)
	})
	t.Run("revoking", func(t *testing.T) {
		_, _, _, r := admitted(t)
		// What admitting a cancellation does to its own turn.
		if _, err := r.begin(false, true, false); err != nil {
			t.Fatal(err)
		}
		want(t, r, task.ErrState, nil)
	})
	t.Run("fenced", func(t *testing.T) {
		_, _, _, r := admitted(t)
		r.Fence()
		want(t, r, task.ErrState, nil)
	})
	t.Run("journal-fenced", func(t *testing.T) {
		j, m, _, r := admitted(t)
		m.uncertain = true
		_, _ = j.Read(filesystemCtx, "task")
		want(t, r, task.ErrUnavailable, task.ErrUnavailable)
	})
	// A journal mutex held across IO must not be waited for.
	t.Run("journal-busy", func(t *testing.T) {
		j, _, _, r := admitted(t)
		j.mu.Lock()
		defer j.mu.Unlock()
		want(t, r, nil, nil)
	})
}

type cancellingProvider struct {
	filesystemProvider
	cancels *int
}

func (cancellingProvider) Supports(context.Context, task.Binding) (task.Capabilities, error) {
	return task.Capabilities{Create: true, Cancel: true}, nil
}
func (p cancellingProvider) DispatchObserved(ctx context.Context, d client.Dispatch, progress func(task.Reference) error, event func(context.Context, task.ExecutionEvent) error) (task.Receipt, error) {
	if d.Intent.Action != task.Cancel {
		return p.filesystemProvider.DispatchObserved(ctx, d, progress, event)
	}
	*p.cancels++
	return task.Receipt{State: task.Known, Reference: d.Intent.Expected, Lifecycle: task.Running, CancelRequested: true}, nil
}

// cancelWait runs one hook at the parent recheck that follows the durable
// cancellation, the third of a control call.
type cancelWait struct {
	filesystemAuthority
	checks int
	hook   func()
}

func (a *cancelWait) RecheckParent(context.Context, task.Parent) error {
	if a.checks++; a.checks == 3 && a.hook != nil {
		a.hook()
	}
	return nil
}

// An admitted cancellation is the one effect its own route's fence or revocation
// must not withhold: withheld, the provider keeps running under an intention that
// stays pending for good. A journal that cannot record it still does.
func TestAdmittedCancellationIsSentOverAWithdrawnRoute(t *testing.T) {
	revoke := func(t *testing.T, r *Route) {
		if err := r.Revoke(filesystemCtx); err != nil {
			t.Error(err)
		}
	}
	type rig struct {
		j *Filesystem
		m *filesystemMemory
		r *Route
		s *tasksvc.Service
		a *cancelWait
	}
	// A revocation fences first and then waits for the writer, which here is the
	// cancellation's own publication.
	revoking := func(t *testing.T, x rig) {
		version := func() uint64 {
			x.r.owner.gate.Lock()
			defer x.r.owner.gate.Unlock()
			return x.r.owner.version
		}
		ran := false
		t.Cleanup(func() {
			if !ran {
				t.Error("the cancellation was never published")
			}
		})
		x.m.publishing = func() {
			ran = true
			done := make(chan struct{})
			t.Cleanup(func() {
				select {
				case <-done:
				case <-time.After(10 * time.Second):
					t.Error("revocation did not end")
				}
			})
			before := version()
			go func() {
				defer close(done)
				revoke(t, x.r)
			}()
			for deadline := time.Now().Add(3 * time.Second); version() == before; time.Sleep(time.Millisecond) {
				if time.Now().After(deadline) {
					t.Error("revocation did not fence during the write")
					return
				}
			}
		}
	}
	for name, c := range map[string]struct {
		before, during func(*testing.T, rig)
		sent           bool
	}{
		"revoked": {before: func(t *testing.T, x rig) { revoke(t, x.r) }, sent: true},
		"expired-status-read": {before: func(t *testing.T, x rig) {
			expired, cancel := context.WithCancel(filesystemCtx)
			cancel()
			if _, err := observed(expired, x.r, filesystemProvider{filesystemReference(task.Codex, "create")}, "task"); err == nil {
				t.Error("expired read answered")
			}
			if err := x.r.WithCurrent(filesystemCtx, func(*task.CurrentBinding) error { return nil }); !errors.Is(err, task.ErrUnavailable) {
				t.Error("expired read did not fence the route", err)
			}
		}, sent: true},
		"fenced-during-the-write":  {before: func(_ *testing.T, x rig) { x.m.publishing = x.r.Fence }, sent: true},
		"revoked-during-the-write": {before: revoking, sent: true},
		"revoked-during-the-wait":  {during: func(t *testing.T, x rig) { revoke(t, x.r) }, sent: true},
		"fenced-during-the-wait":   {during: func(_ *testing.T, x rig) { x.r.Fence() }, sent: true},
		"journal-fenced-during-the-wait": {during: func(_ *testing.T, x rig) {
			x.m.uncertain = true
			_, _ = x.j.Read(filesystemCtx, "task")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			j, m := filesystemFixture(t)
			o, _ := New(j, "task")
			r, _ := o.Select(ownerSelection())
			authority := &cancelWait{filesystemAuthority: filesystemAuthority{filesystemBinding(task.Codex)}}
			cancels := 0
			providers := map[task.Provider]client.Provider{task.Codex: cancellingProvider{filesystemProvider{filesystemReference(task.Codex, "create")}, &cancels}}
			service, err := tasksvc.NewOwned(r, authority, providers, intent.Fingerprint, providerclient.NewProgress)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := service.Create(filesystemCtx, tasksvc.CreateCommand{OperationID: "create", TaskID: "task", Message: "keep running",
				Selection: task.Selection{Provider: task.Codex, ProjectID: "project", WorkspaceID: "writer", ModelAlias: "selected", Effort: "high"},
				Parent:    task.Parent{ThreadID: "parent", TurnID: "turn"}}); err != nil {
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
			out, err := service.CancelExact(filesystemCtx, tasksvc.CancelExactCommand{OperationID: "cancel", TaskID: "task", ExpectedDispatchID: "create", ExpectedReference: filesystemReference(task.Codex, "create")})
			if err != nil {
				t.Fatal(err)
			}
			op, err := j.Lookup(filesystemCtx, "cancel")
			if err != nil || op == nil {
				t.Fatal(op, err)
			}
			if !c.sent {
				if cancels != 0 || out.Receipt != (task.Receipt{State: task.Uncertain}) || op.Settled {
					t.Fatal("cancellation sent over a journal that cannot record it", cancels, out.Receipt, op.Settled)
				}
				return
			}
			snapshot, err := j.Read(filesystemCtx, "task")
			if cancels != 1 || out.Receipt.State != task.Known || !out.Receipt.CancelRequested || !op.Settled || err != nil || snapshot.Pending != "" {
				t.Fatal("cancellation withheld", cancels, out.Receipt, op.Settled, err)
			}
		})
	}
}

func TestSendableReturnsWhileTheGateIsHeld(t *testing.T) {
	j, _ := filesystemFixture(t)
	_, r, _, _ := reservationOwner(t, j)
	held, release, checked := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	holder := make(chan error, 1)
	go func() {
		holder <- r.WithCurrent(filesystemCtx, func(*task.CurrentBinding) error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held
	go func() { checked <- r.Sendable(task.Create) }()
	select {
	case err := <-checked:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(3 * time.Second):
		t.Error("route check waited for the gate")
	}
	close(release)
	if err := <-holder; err != nil {
		t.Fatal(err)
	}
}

// Sendable reads only what was published, so each writer of binding and
// closedEpoch is driven on its own here: one that does not republish fails.
func TestEveryWriterRepublishesWhatSendableReads(t *testing.T) {
	selected := func(t *testing.T) (*Owner, *Route) {
		j, _ := filesystemFixture(t)
		o, _ := New(j, "task")
		r, err := o.Select(ownerSelection())
		if err != nil {
			t.Fatal(err)
		}
		return o, r
	}
	published := func(t *testing.T, o *Owner, r *Route, create error) {
		t.Helper()
		if got := o.seen.Load(); got == nil || *got != (standing{o.binding, o.closedEpoch}) {
			t.Fatal("stale publication", got, o.binding, o.closedEpoch)
		}
		if got := r.Sendable(task.Create); got != create {
			t.Fatal("create", got, "want", create)
		}
	}
	launched := func(t *testing.T) (*Owner, *Route) {
		o, r := selected(t)
		if _, err := r.begin(true, false, false); err != nil {
			t.Fatal(err)
		}
		return o, r
	}
	t.Run("nothing", func(t *testing.T) {
		_, r := selected(t)
		if err := r.Sendable(task.Cancel); err != task.ErrUnavailable {
			t.Fatal("unbound route sendable", err)
		}
	})
	t.Run("begin", func(t *testing.T) {
		o, r := launched(t)
		published(t, o, r, nil)
		if _, err := r.begin(false, true, false); err != nil {
			t.Fatal(err)
		}
		published(t, o, r, task.ErrState)
	})
	t.Run("published", func(t *testing.T) {
		o, r := launched(t)
		version, err := r.begin(false, false, false)
		if err != nil || !r.published(version, task.AdmissionClosed, false) {
			t.Fatal(err)
		}
		published(t, o, r, task.ErrState)
	})
	t.Run("unbegun", func(t *testing.T) {
		o, r := selected(t)
		version, err := r.begin(true, false, false)
		if err != nil {
			t.Fatal(err)
		}
		r.unbegun(version, task.AdmissionBinding{})
		published(t, o, r, task.ErrUnavailable)
	})
	t.Run("fence", func(t *testing.T) {
		o, r := launched(t)
		r.Fence()
		published(t, o, r, task.ErrState)
	})
}
