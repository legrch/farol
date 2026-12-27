//go:build darwin || linux

package fence

import (
	"context"
	"errors"
	"testing"
	"time"

	files "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/fence"
)

type closedRecords struct {
	settled bool
	err     error
	calls   int
	check   func()
}

func (r *closedRecords) Settled(context.Context) (bool, error) {
	r.calls++
	if r.check != nil {
		r.check()
	}
	return r.settled, r.err
}

func closedFiles(t *testing.T, root string) *files.Drain {
	t.Helper()
	f, err := files.ForDrain(root, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// Both exclusions must be available to a new owner after a refusal or Close.
func closedLocksFree(t *testing.T, root string) {
	t.Helper()
	f, err := files.New(root)
	if err != nil {
		t.Fatal(err)
	}
	mutation, err := f.Mutation(ctx, 0)
	if err != nil {
		t.Fatalf("mutation remains held: %v", err)
	}
	admission, busy, err := f.Admission(ctx, true)
	if err != nil || busy {
		_ = mutation.Release()
		t.Fatalf("admission remains held: busy=%v err=%v", busy, err)
	}
	if err := admission.Release(); err != nil {
		t.Fatal(err)
	}
	if err := mutation.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestDrainClosedRefusesBusyAndShell(t *testing.T) {
	for _, reason := range []string{"busy", "shell"} {
		t.Run(reason, func(t *testing.T) {
			s, _, root := fixture(t)
			live, err := s.Acquire(ctx, AcquireCommand{})
			if err != nil {
				t.Fatal(err)
			}
			if reason == "busy" {
				defer live.Lock.Release()
			} else {
				if _, err := s.Reserve(ctx, ReserveCommand{OperationID: "closed-shell"}); err != nil {
					t.Fatal(err)
				}
				if err := live.Lock.Release(); err != nil {
					t.Fatal(err)
				}
			}
			records := &closedRecords{settled: true}
			held, err := DrainClosed(ctx, closedFiles(t, root), records, time.Now)
			if err == nil {
				_ = held.Close()
				t.Fatal("drain admitted despite", reason)
			}
			if records.calls != 0 {
				t.Fatal("read retired work before exclusive admission")
			}
			if reason == "busy" {
				// The live admission remains held, but the mutation exclusion must be released.
				f, e := files.New(root)
				if e != nil {
					t.Fatal(e)
				}
				m, e := f.Mutation(ctx, 0)
				if e != nil {
					t.Fatal("mutation remains held", e)
				}
				if e = m.Release(); e != nil {
					t.Fatal(e)
				}
			} else {
				closedLocksFree(t, root)
			}
		})
	}
}

func TestDrainClosedRefusesUnsettledOrUnreadableAndReleases(t *testing.T) {
	for _, tc := range []struct {
		name    string
		records closedRecords
	}{
		{"unsettled", closedRecords{}},
		{"unreadable", closedRecords{err: errors.New("unreadable")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, root := fixture(t)
			held, err := DrainClosed(ctx, closedFiles(t, root), &tc.records, time.Now)
			if err == nil {
				_ = held.Close()
				t.Fatal("drain admitted", tc.name)
			}
			if tc.records.calls == 0 {
				t.Fatal("retired records were not read")
			}
			closedLocksFree(t, root)
		})
	}
}

func TestDrainClosedRechecksAndLatchesFailure(t *testing.T) {
	_, _, root := fixture(t)
	r := &closedRecords{settled: true}
	r.check = func() {
		f, err := files.New(root)
		if err != nil {
			t.Fatal(err)
		}
		m, err := f.Mutation(ctx, 0)
		if err == nil {
			_ = m.Release()
			t.Fatal("records read without mutation lock")
		}
		lock, busy, err := f.Admission(ctx, true)
		if err != nil {
			t.Fatal(err)
		}
		if !busy {
			_ = lock.Release()
			t.Fatal("records read without admission lock")
		}
	}
	held, err := DrainClosed(ctx, closedFiles(t, root), r, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	before := r.calls
	if err := held.Check(ctx); err != nil {
		t.Fatal(err)
	}
	if r.calls <= before {
		t.Fatal("check did not re-read retired records")
	}
	r.settled = false
	if err := held.Check(ctx); err == nil {
		t.Fatal("changed records admitted")
	}
	r.settled = true
	if err := held.Check(ctx); err == nil {
		t.Fatal("failure was not latched")
	}
	if err := held.Close(); err != nil {
		t.Fatal(err)
	}
	if err := held.Check(ctx); err == nil {
		t.Fatal("check after close succeeded")
	}
	closedLocksFree(t, root)
}
