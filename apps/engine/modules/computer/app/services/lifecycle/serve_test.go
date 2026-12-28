//go:build darwin || linux

package lifecycle

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	execution "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

var fencedClasses = []Class{Working, Changing, Searching, Settling}

func (m membership) serve(cmd ServeCommand) error {
	_, err := m.Serve(ctx, cmd)
	return err
}

func never(t *testing.T) func(context.Context, Under) {
	return func(context.Context, Under) { t.Error("a refused call ran") }
}

func TestOnlyARecordPassesAStandingStopAndTheFence(t *testing.T) {
	m := joined(t)
	for i, class := range fencedClasses {
		if err := m.serve(ServeCommand{Class: class, Run: func(ctx context.Context, under Under) {
			if under.Stands == nil || under.Stands(ctx) || (under.Ending != nil) != (class == Settling) || (m.fence.giveWay != nil) != (class == Searching) {
				t.Error("what the call was told", class, under)
			}
		}}); err != nil {
			t.Fatal(class, err)
		}
		m.fence.balanced(t, i+1)
	}
	stop(t, m.owner)
	for _, class := range fencedClasses {
		if err := m.serve(ServeCommand{Class: class, Run: never(t)}); !errors.Is(err, domain.ErrStopping) {
			t.Fatal(class, err)
		}
	}
	ran := false
	if err := m.serve(ServeCommand{Class: Recording, Run: func(_ context.Context, under Under) { ran = under.Stands == nil && under.Ending == nil }}); err != nil || !ran {
		t.Fatal(ran, err)
	}
	m.fence.balanced(t, len(fencedClasses))
}

func TestAStopDuringTheWaitForTheFenceRunsNothing(t *testing.T) {
	for _, class := range fencedClasses {
		m := joined(t)
		m.fence.admitting = func() { stop(t, m.owner) }
		if err := m.serve(ServeCommand{Class: class, Run: never(t)}); !errors.Is(err, domain.ErrStopping) {
			t.Fatal(class, err)
		}
		m.fence.balanced(t, 1)
		m = joined(t)
		m.fence.admitting, m.fence.release = func() { stop(t, m.owner) }, errDisk
		if err := m.serve(ServeCommand{Class: class, Run: never(t)}); !errors.Is(err, execution.ErrRelease) {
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
		{Working, false, domain.ErrOvertaken}, {Working, true, domain.ErrOvertaken}, {Changing, true, domain.ErrOvertaken},
		{Searching, false, domain.ErrStopping}, {Settling, false, domain.ErrOvertaken}, {Settling, true, nil},
	} {
		m := joined(t)
		err := m.serve(ServeCommand{Class: row.class, Says: row.says, Run: func(ctx context.Context, under Under) {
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
		}})
		// The refusal and the unknown outcome have one code.
		if failure.Of(err) != failure.Of(row.want) || !errors.Is(err, row.want) {
			t.Fatal(row, err)
		}
		m.fence.balanced(t, 1)
	}
}

// Another owner's Stop is only its marker: the look finds it.
func TestAnotherOwnersStopReachesACallUnderWay(t *testing.T) {
	for class, want := range map[Class]error{Searching: domain.ErrStopping, Settling: domain.ErrOvertaken} {
		m := joined(t)
		done := m.looking()
		if err := m.serve(ServeCommand{Class: class, Run: func(ctx context.Context, under Under) {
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
		}}); !errors.Is(err, want) {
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
		m.fence.giveWay(execution.ErrDraining)
		<-ctx.Done()
	}
	if err := m.serve(ServeCommand{Class: Searching, Run: run}); !errors.Is(err, execution.ErrDraining) {
		t.Fatal(err)
	}
	m.fence.release = errDisk
	if err := m.serve(ServeCommand{Class: Searching, Run: run}); !errors.Is(err, execution.ErrRelease) {
		t.Fatal(err)
	}
}

// An admission that is not given up is said whatever else happened.
func TestAFailedReleaseLeavesTheOutcomeUnknown(t *testing.T) {
	for _, class := range fencedClasses {
		m := joined(t)
		m.fence.release = errDisk
		if err := m.serve(ServeCommand{Class: class, Says: true, Run: func(context.Context, Under) { stop(t, m.owner) }}); !errors.Is(err, execution.ErrRelease) {
			t.Fatal(class, err)
		}
	}
}

// So is that of an admission which was refused, although a Stop or whoever takes
// the fence alone came meanwhile.
func TestARefusedAdmissionThatStaysHeldIsSaidUnderAStop(t *testing.T) {
	for _, class := range fencedClasses {
		m := joined(t)
		m.fence.refusal = errors.Join(execution.ErrRelease, execution.ErrActive, errDisk)
		m.fence.admitting = func() { stop(t, m.owner) }
		if err := m.serve(ServeCommand{Class: class, Run: never(t)}); !errors.Is(err, execution.ErrRelease) || failure.Of(err) != failure.Unknown {
			t.Fatal(class, err)
		}
	}
}

func TestACallThatPanicsLeavesNothingHeld(t *testing.T) {
	for _, class := range fencedClasses {
		m, working := joined(t), 0
		m.Work = func() (func(), bool) {
			working++
			return func() { working-- }, true
		}
		func() {
			defer func() {
				if recover() == nil {
					t.Error("the panic was kept", class)
				}
			}()
			_ = m.serve(ServeCommand{Class: class, Run: func(context.Context, Under) { panic("call") }})
		}()
		m.fence.balanced(t, 1)
		if err := depart(m.Connection); err != nil || working != 0 {
			t.Fatal(class, working, err)
		}
	}
}

func TestAnUpdateKeepsOutChangesAlone(t *testing.T) {
	m, asked := joined(t), 0
	m.Work = func() (func(), bool) {
		asked++
		return nil, false
	}
	if err := m.serve(ServeCommand{Class: Changing, Run: never(t)}); !errors.Is(err, domain.ErrUpdating) || asked != 1 {
		t.Fatal(asked, err)
	}
	m.fence.balanced(t, 0)
	for _, class := range []Class{Working, Recording, Searching, Settling} {
		if err := m.serve(ServeCommand{Class: class, Run: func(context.Context, Under) {}}); err != nil || asked != 1 {
			t.Fatal(class, asked, err)
		}
	}
}

func TestAMarkerThatCannotBeReadCountsAsAStop(t *testing.T) {
	m := joined(t)
	m.lifetime = unread{m.owner}
	for _, class := range fencedClasses {
		if err := m.serve(ServeCommand{Class: class, Run: never(t)}); !errors.Is(err, domain.ErrStopping) {
			t.Fatal(class, err)
		}
	}
	m.fence.balanced(t, 0)
}
