package admission

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
)

func TestWithCurrentIsNilBeforeAdmissionAndFenceClosesIt(t *testing.T) {
	_, m := filesystemFixture(t)
	o, _ := New(m, "task", &atomic.Pointer[task.Standing]{})
	r, _ := o.Select(ownerSelection())
	reservationCurrent(t, r, false)
	i, next := filesystemCreate(t, task.Codex)
	if out, err := r.Admit(filesystemCtx, repoport.AdmitParams{
		Intent:   i,
		Revision: 0,
		Prepared: next,
	}); err != nil || !out.Claimed {
		t.Fatal(out, err)
	}
	reservationCurrent(t, r, true)
	r.Fence()
	if err := r.WithCurrent(filesystemCtx, func(*task.CurrentBinding) error { return nil }); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal("fenced route still readable", err)
	}
	if err := r.WithCurrent(filesystemCtx, nil); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(filesystemCtx)
	cancel()
	if err := r.WithCurrent(ctx, func(*task.CurrentBinding) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestAnotherBindingCannotFenceTheActiveRoute(t *testing.T) {
	_, m := filesystemFixture(t)
	o, active, _, _ := reservationOwner(t, m)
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
	for name, fail := range map[string]func(*testing.T, *taskrepo.Filesystem, *disk, *Route){
		"unreadable": func(_ *testing.T, _ *taskrepo.Filesystem, m *disk, other *Route) {
			m.damage([]byte("{"))
			_, _ = other.Lookup(filesystemCtx, "missing")
		},
		"uncertain": func(_ *testing.T, _ *taskrepo.Filesystem, m *disk, other *Route) {
			m.doubt()
			_, _ = other.Lookup(filesystemCtx, "missing")
		},
		"closed": func(t *testing.T, j *taskrepo.Filesystem, _ *disk, _ *Route) {
			if err := j.Close(); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			j, m := filesystemFixture(t)
			_, active, _, _ := reservationOwner(t, m)
			reservationCurrent(t, active, true)
			selection := ownerSelection()
			selection.TaskID = "other"
			o, err := New(m, "other", &atomic.Pointer[task.Standing]{})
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
			reads, called := m.reads.Load(), false
			err = active.WithCurrent(filesystemCtx, func(*task.CurrentBinding) error { called = true; return nil })
			if err != domain.ErrUnavailable || called || m.reads.Load() != reads {
				t.Fatal("an uncertain journal still admits", err, called, m.reads.Load()-reads)
			}
		})
	}
}

func TestSendableRefusesOnlyWhatCannotBeUndone(t *testing.T) {
	admitted := func(t *testing.T) (*taskrepo.Filesystem, *disk, *Capability, *Route) {
		j, m := filesystemFixture(t)
		o, _ := New(m, "task", &atomic.Pointer[task.Standing]{})
		r, _ := o.Select(ownerSelection())
		i, next := filesystemCreate(t, task.Codex)
		if out, err := r.Admit(filesystemCtx, repoport.AdmitParams{
			Intent:   i,
			Revision: 0,
			Prepared: next,
		}); err != nil || !out.Claimed {
			t.Fatal(out, err)
		}
		return j, m, o, r
	}
	newer := func(t *testing.T, o *Capability) *Route {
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
		want(t, newer(t, o), domain.ErrUnavailable, domain.ErrUnavailable)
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
		want(t, r, domain.ErrState, nil)
	})
	t.Run("fenced", func(t *testing.T) {
		_, _, _, r := admitted(t)
		r.Fence()
		want(t, r, domain.ErrState, nil)
	})
	t.Run("journal-fenced", func(t *testing.T) {
		j, m, _, r := admitted(t)
		m.doubt()
		_, _ = j.Read(filesystemCtx, "task")
		want(t, r, domain.ErrUnavailable, domain.ErrUnavailable)
	})
	// A journal mutex held across IO must not be waited for.
	t.Run("journal-busy", func(t *testing.T) {
		j, _, _, r := admitted(t)
		held := &parked{
			Context: filesystemCtx,
			entered: make(chan struct{}),
			release: make(chan struct{}),
		}
		read := make(chan error, 1)
		go func() {
			_, err := j.Read(held, "task")
			read <- err
		}()
		<-held.entered
		defer func() {
			close(held.release)
			if err := <-read; err != nil {
				t.Error(err)
			}
		}()
		want(t, r, nil, nil)
	})
}

func TestSendableReturnsWhileTheGateIsHeld(t *testing.T) {
	_, m := filesystemFixture(t)
	_, r, _, _ := reservationOwner(t, m)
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

// pausedStanding holds a writer at the moment it publishes.
type pausedStanding struct {
	atomic.Pointer[task.Standing]
	pause   atomic.Bool
	entered chan struct{}
	release chan struct{}
}

func (p *pausedStanding) Store(next *task.Standing) {
	if p.pause.Load() {
		close(p.entered)
		<-p.release
	}
	p.Pointer.Store(next)
}

// A writer that stops while it publishes holds the gate. Sendable answers from
// what stood before, and sees the fence once it is published.
func TestSendableReturnsWhileAWriterPublishes(t *testing.T) {
	_, m := filesystemFixture(t)
	o, r, _, _ := reservationOwner(t, m)
	cell := &pausedStanding{
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	cell.Store(o.seen.Load())
	cell.pause.Store(true)
	o.seen = cell
	fenced := make(chan struct{})
	go func() { r.Fence(); close(fenced) }()
	<-cell.entered
	checked := make(chan error, 1)
	go func() { checked <- r.Sendable(task.Create) }()
	select {
	case err := <-checked:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(3 * time.Second):
		t.Error("route check waited for a writer that publishes")
	}
	close(cell.release)
	<-fenced
	if err := r.Sendable(task.Create); err != domain.ErrState {
		t.Fatal("the fence was not seen", err)
	}
}

// Sendable reads only what was published, so each writer of binding and
// closedEpoch is driven on its own here: one that does not republish fails.
func TestEveryWriterRepublishesWhatSendableReads(t *testing.T) {
	selected := func(t *testing.T) (*Capability, *Route) {
		_, m := filesystemFixture(t)
		o, _ := New(m, "task", &atomic.Pointer[task.Standing]{})
		r, err := o.Select(ownerSelection())
		if err != nil {
			t.Fatal(err)
		}
		return o, r
	}
	published := func(t *testing.T, o *Capability, r *Route, create error) {
		t.Helper()
		got := o.seen.Load()
		if got == nil || *got != (task.Standing{
			Binding:     o.binding,
			ClosedEpoch: o.closedEpoch,
		}) {
			t.Fatal("stale publication", got, o.binding, o.closedEpoch)
		}
		if got := r.Sendable(task.Create); got != create {
			t.Fatal("create", got, "want", create)
		}
	}
	launched := func(t *testing.T) (*Capability, *Route) {
		o, r := selected(t)
		if _, err := r.begin(true, false, false); err != nil {
			t.Fatal(err)
		}
		return o, r
	}
	t.Run("nothing", func(t *testing.T) {
		_, r := selected(t)
		if err := r.Sendable(task.Cancel); err != domain.ErrUnavailable {
			t.Fatal("unbound route sendable", err)
		}
	})
	t.Run("begin", func(t *testing.T) {
		o, r := launched(t)
		published(t, o, r, nil)
		if _, err := r.begin(false, true, false); err != nil {
			t.Fatal(err)
		}
		published(t, o, r, domain.ErrState)
	})
	t.Run("published", func(t *testing.T) {
		o, r := launched(t)
		version, err := r.begin(false, false, false)
		if err != nil || !r.published(version, task.AdmissionClosed, false) {
			t.Fatal(err)
		}
		published(t, o, r, domain.ErrState)
	})
	t.Run("unbegun", func(t *testing.T) {
		o, r := selected(t)
		version, err := r.begin(true, false, false)
		if err != nil {
			t.Fatal(err)
		}
		r.unbegun(version, task.AdmissionBinding{})
		published(t, o, r, domain.ErrUnavailable)
	})
	t.Run("fence", func(t *testing.T) {
		o, r := launched(t)
		r.Fence()
		published(t, o, r, domain.ErrState)
	})
}

// Sendable is asked by many goroutines while writers republish what it reads.
func TestSendableReadsBesideItsWriters(t *testing.T) {
	_, m := filesystemFixture(t)
	_, r, _, _ := reservationOwner(t, m)
	stop := make(chan struct{})
	var readers, writers sync.WaitGroup
	for range 8 {
		readers.Go(func() {
			for {
				if err := r.Sendable(task.Create); err != nil && err != domain.ErrState {
					t.Error(err)
					return
				}
				select {
				case <-stop:
					return
				default:
				}
			}
		})
	}
	writers.Go(func() {
		for range 200 {
			if version, err := r.begin(false, false, false); err != nil {
				t.Error(err)
			} else {
				// Another writer may have overtaken this publication.
				r.published(version, task.AdmissionActive, false)
			}
		}
	})
	writers.Go(func() {
		for range 200 {
			r.Fence()
		}
	})
	writers.Wait()
	close(stop)
	readers.Wait()
	if err := r.Sendable(task.Create); err != domain.ErrState {
		t.Fatal("a fence was not published", err)
	}
}
