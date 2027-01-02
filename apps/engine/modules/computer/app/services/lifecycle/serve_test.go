//go:build darwin || linux

package lifecycle

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

var fencedClasses = []Class{working, Searching, Settling}

func never(t *testing.T) func(context.Context, Under) {
	return func(context.Context, Under) { t.Error("a refused call ran") }
}

func TestOnlyARecordPassesAStandingStopAndTheFence(t *testing.T) {
	m := joined(t)
	for i, class := range fencedClasses {
		if err := m.Serve(ctx, class, false, func(ctx context.Context, under Under) {
			if under.Stands == nil || under.Stands(ctx) || (under.Ending != nil) != (class == Settling) || (m.fence.giveWay != nil) != (class == Searching) {
				t.Error("what the call was told", class, under)
			}
		}); err != nil {
			t.Fatal(class, err)
		}
		m.fence.balanced(t, i+1)
	}
	stop(t, m.owner)
	for _, class := range fencedClasses {
		if err := m.Serve(ctx, class, false, never(t)); !errors.Is(err, domain.ErrLifecycleStopping) {
			t.Fatal(class, err)
		}
	}
	ran := false
	if err := m.Serve(ctx, Recording, false, func(_ context.Context, under Under) { ran = under.Stands == nil && under.Ending == nil }); err != nil || !ran {
		t.Fatal(ran, err)
	}
	m.fence.balanced(t, len(fencedClasses))
}

func TestAStopDuringTheWaitForTheFenceRunsNothing(t *testing.T) {
	for _, class := range fencedClasses {
		m := joined(t)
		m.fence.admitting = func() { stop(t, m.owner) }
		if err := m.Serve(ctx, class, false, never(t)); !errors.Is(err, domain.ErrLifecycleStopping) {
			t.Fatal(class, err)
		}
		m.fence.balanced(t, 1)
		m = joined(t)
		m.fence.admitting, m.fence.release = func() { stop(t, m.owner) }, errDisk
		if err := m.Serve(ctx, class, false, never(t)); !errors.Is(err, domain.ErrFenceRelease) {
			t.Fatal(class, err)
		}
	}
}

// A Stop that overtook a call leaves its outcome unknown. A search is refused
// instead, and a change that was told of the Stop is believed.
func TestAStopUnderACall(t *testing.T) {
	for _, row := range []struct {
		class Class
		says  bool
		want  error
	}{
		{working, false, domain.ErrLifecycleOvertaken}, {working, true, domain.ErrLifecycleOvertaken},
		{Searching, false, domain.ErrLifecycleStopping}, {Settling, false, domain.ErrLifecycleOvertaken}, {Settling, true, nil},
	} {
		m := joined(t)
		err := m.Serve(ctx, row.class, row.says, func(ctx context.Context, under Under) {
			stop(t, m.owner)
			if !under.Stands(ctx) {
				t.Error("the Stop does not stand", row)
			}
			switch row.class {
			case Searching:
				<-ctx.Done()
			case Settling:
				<-under.Ending
				if ctx.Err() != nil {
					t.Error("the call was cut")
				}
			}
		})
		// The refusal and the unknown outcome have one code.
		if failure.Of(err) != failure.Of(row.want) || !errors.Is(err, row.want) {
			t.Fatal(row, err)
		}
		m.fence.balanced(t, 1)
	}
}

// Another owner's Stop is only its marker: the look finds it.
func TestAnotherOwnersStopReachesACallUnderWay(t *testing.T) {
	for class, want := range map[Class]error{
		Searching: domain.ErrLifecycleStopping,
		Settling:  domain.ErrLifecycleOvertaken,
	} {
		m := joined(t)
		done := m.looking()
		if err := m.Serve(ctx, class, false, func(ctx context.Context, under Under) {
			// The looks before the call are over.
			for len(done) > 0 {
				<-done
			}
			// Nothing stands yet, so this look changes nothing.
			m.fire(t, 0)
			m.looked(t, done)
			stop(t, m.other(t))
			m.fire(t, 0)
			select {
			case <-ctx.Done():
			case <-under.Ending:
			}
		}); !errors.Is(err, want) {
			t.Fatal(class, err)
		}
		if asked := m.timers.Durations(); len(asked) != 1 || asked[0] != watch {
			t.Fatal(asked)
		}
	}
}

func TestASearchGivesWayToWhoeverTakesTheFenceAlone(t *testing.T) {
	m := joined(t)
	run := func(ctx context.Context, _ Under) {
		m.fence.giveWay(domain.ErrFenceActive)
		<-ctx.Done()
	}
	if err := m.Serve(ctx, Searching, false, run); !errors.Is(err, domain.ErrFenceActive) {
		t.Fatal(err)
	}
	m.fence.release = errDisk
	if err := m.Serve(ctx, Searching, false, run); !errors.Is(err, domain.ErrFenceRelease) {
		t.Fatal(err)
	}
}

// An admission that is not given up is said whatever else happened.
func TestAFailedReleaseLeavesTheOutcomeUnknown(t *testing.T) {
	for _, class := range fencedClasses {
		m := joined(t)
		m.fence.release = errDisk
		if err := m.Serve(ctx, class, true, func(context.Context, Under) { stop(t, m.owner) }); !errors.Is(err, domain.ErrFenceRelease) {
			t.Fatal(class, err)
		}
	}
}

// So is that of an admission which was refused, although a Stop or whoever takes
// the fence alone came meanwhile.
func TestARefusedAdmissionThatStaysHeldIsSaidUnderAStop(t *testing.T) {
	for _, class := range fencedClasses {
		m := joined(t)
		m.fence.refusal = errors.Join(domain.ErrFenceRelease, domain.ErrFenceActive, errDisk)
		m.fence.admitting = func() { stop(t, m.owner) }
		if err := m.Serve(ctx, class, false, never(t)); !errors.Is(err, domain.ErrFenceRelease) || failure.Of(err) != failure.Unknown {
			t.Fatal(class, err)
		}
	}
}

func TestACallThatPanicsLeavesNothingHeld(t *testing.T) {
	for _, class := range fencedClasses {
		m := joined(t)
		func() {
			defer func() {
				if recover() == nil {
					t.Error("the panic was kept", class)
				}
			}()
			_ = m.Serve(ctx, class, false, func(context.Context, Under) { panic("call") })
		}()
		m.fence.balanced(t, 1)
		if err := depart(m.Service); err != nil {
			t.Fatal(class, err)
		}
	}
}

func TestAMarkerThatCannotBeReadCountsAsAStop(t *testing.T) {
	m := joined(t)
	m.deps.Root = unread{m.owner}
	for _, class := range fencedClasses {
		if err := m.Serve(ctx, class, false, never(t)); !errors.Is(err, domain.ErrLifecycleStopping) {
			t.Fatal(class, err)
		}
	}
	m.fence.balanced(t, 0)
}

// balanced requires n admissions, each given up.
func (o *open) balanced(t *testing.T, n int) {
	t.Helper()
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.admitted != n || o.given != n {
		t.Fatal("admitted and given up", o.admitted, o.given, "want", n)
	}
}
