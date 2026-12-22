package task

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/modules/task/app/port"
	tasksvc "github.com/legrch/farol/modules/task/app/services/task"
	"github.com/legrch/farol/modules/task/domain/task"
	providerclient "github.com/legrch/farol/modules/task/infra/clients/provider"
	"github.com/legrch/farol/modules/task/infra/intent"
)

func ownerSelection() port.CurrentBinding {
	return port.CurrentBinding{OwnerID: "owner", SessionID: "authority-session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "farol-turn"}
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
	if err := r.WithCurrent(filesystemCtx, func(*port.CurrentBinding) error { return nil }); !errors.Is(err, task.ErrUnavailable) {
		t.Fatal("fenced route still readable", err)
	}
	if err := r.WithCurrent(filesystemCtx, nil); !errors.Is(err, task.ErrUnavailable) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(filesystemCtx)
	cancel()
	if err := r.WithCurrent(ctx, func(*port.CurrentBinding) error { return nil }); !errors.Is(err, context.Canceled) {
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

func (p countingProvider) Dispatch(ctx context.Context, d port.Dispatch, progress func(task.Reference) error) (task.Receipt, error) {
	*p.sent++
	return p.filesystemProvider.Dispatch(ctx, d, progress)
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
			providers := map[task.Provider]port.Provider{task.Codex: countingProvider{filesystemProvider{filesystemReference(task.Codex, "create")}, &sent}}
			service, err := tasksvc.NewOwned(r, authority, providers, nil, intent.Fingerprint, providerclient.NewProgress)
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
					Selection: port.Selection{Provider: task.Codex, ProjectID: "project", WorkspaceID: "writer", ModelAlias: "selected", Effort: "high"},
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
		if got := r.Sendable(task.Cancel); got != cancel {
			t.Fatal("cancel", got, "want", cancel)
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
		want(t, r, task.ErrUnavailable, task.ErrUnavailable)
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
