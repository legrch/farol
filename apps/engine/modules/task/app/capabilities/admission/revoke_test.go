package admission

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
)

func TestRevokeWithoutTaskIsNotFound(t *testing.T) {
	_, m := filesystemFixture(t)
	o, _ := New(m, "task", &atomic.Pointer[task.Standing]{})
	r, _ := o.Select(ownerSelection())
	if err := r.Revoke(filesystemCtx); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal(err)
	}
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
		j *taskrepo.Filesystem
		m *disk
		r *Route
		s capability.HandoffTurn
		a *cancelWait
	}
	// A revocation fences first and then waits for the writer, which here is the
	// cancellation's own publication.
	revoking := func(t *testing.T, x rig) {
		version := func() uint64 {
			x.r.owner.gate.lock()
			defer x.r.owner.gate.unlock()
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
			if err := x.r.WithCurrent(filesystemCtx, func(*task.CurrentBinding) error { return nil }); !errors.Is(err, domain.ErrUnavailable) {
				t.Error("expired read did not fence the route", err)
			}
		}, sent: true},
		"fenced-during-the-write":  {before: func(_ *testing.T, x rig) { x.m.publishing = x.r.Fence }, sent: true},
		"revoked-during-the-write": {before: revoking, sent: true},
		"revoked-during-the-wait":  {during: func(t *testing.T, x rig) { revoke(t, x.r) }, sent: true},
		"fenced-during-the-wait":   {during: func(_ *testing.T, x rig) { x.r.Fence() }, sent: true},
		"journal-fenced-during-the-wait": {during: func(_ *testing.T, x rig) {
			x.m.doubt()
			_, _ = x.j.Read(filesystemCtx, "task")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			j, m := filesystemFixture(t)
			o, _ := New(m, "task", &atomic.Pointer[task.Standing]{})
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
			out, err := service.Apply(filesystemCtx, capability.HandoffEffect{Action: task.Cancel, OperationID: "cancel", TaskID: "task", DispatchID: "create", Expected: filesystemReference(task.Codex, "create")})
			if err != nil {
				t.Fatal(err)
			}
			op, err := j.Lookup(filesystemCtx, "cancel")
			if err != nil || op == nil {
				t.Fatal(op, err)
			}
			if !c.sent {
				if cancels != 0 || out != (task.Receipt{State: task.Uncertain}) || op.Settled {
					t.Fatal("cancellation sent over a journal that cannot record it", cancels, out, op.Settled)
				}
				return
			}
			snapshot, err := j.Read(filesystemCtx, "task")
			if cancels != 1 || out.State != task.Known || !out.CancelRequested || !op.Settled || err != nil || snapshot.Pending != "" {
				t.Fatal("cancellation withheld", cancels, out, op.Settled, err)
			}
		})
	}
}
