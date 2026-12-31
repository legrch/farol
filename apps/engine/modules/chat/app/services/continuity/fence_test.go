package continuity

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

// The last record is what sends the next launch into the store, so none comes
// down before the missing ones were raised, or something else stands.
func TestNoFenceComesDownBeforeTheRecoveryConcluded(t *testing.T) {
	for name, c := range map[string]struct {
		run    bool
		none   bool
		err    error
		fence  session.Fence
		follow bool
	}{
		"not run":                     {},
		"nothing stood":               {run: true, none: true, follow: true},
		"reconciled":                  {run: true, fence: session.Fence{Status: session.FenceReconciled}, follow: true},
		"the store was not read":      {run: true, fence: session.Fence{Status: session.FenceKept, Code: storeUnreadable}},
		"a task was not read":         {run: true, fence: session.Fence{Status: session.FenceKept, Code: taskUnreadable}},
		"held by the sentinel":        {run: true, fence: session.Fence{Status: session.FenceKept, Code: fenceUnreconciled, Held: true}, follow: true},
		"not even the sentinel holds": {run: true, fence: session.Fence{Status: session.FenceKept, Code: fenceUnreconciled}},
		"failed":                      {run: true, err: failed},
	} {
		t.Run(name, func(t *testing.T) {
			records := &fences{standing: !c.none}
			held, during := HoldFences(records), 0
			down := func() {
				if held.Lower(context.Background(), "operation") != nil || held.Release(context.Background(), "task") != nil {
					t.Fatal("refused")
				}
			}
			store := &restorer{err: c.err, answer: RestoreResult{Fence: c.fence}}
			store.during = func() { down(); during = len(records.lowered) + len(records.released) }
			r := New(held, store)
			down()
			if len(records.lowered)+len(records.released) != 0 {
				t.Fatal("before it ran")
			}
			if c.run {
				if _, err := r.Run(context.Background(), RunCommand{}); err != nil {
					t.Fatal(err)
				}
			}
			down()
			if during != 0 || (len(records.lowered) == 1) != c.follow || (len(records.released) == 1) != c.follow {
				t.Fatal(during, records.lowered, records.released)
			}
		})
	}
}
