package host

import (
	"context"
	"testing"
)

func TestAKindIsUnderWayWhileAnyEntryOfItIs(t *testing.T) {
	s := open(t)
	enter(t, s, "one", ChatTask)
	enter(t, s, "two", CodexTask)
	enter(t, s, "three", CodexTask)
	if got := facts(t, s); !got.Task || got.Editing {
		t.Fatalf("%+v", got)
	}
	leave(t, s, "one")
	leave(t, s, "two")
	if !facts(t, s).Task {
		t.Fatal("one task is left")
	}
	leave(t, s, "three")
	leave(t, s, "three")
	leave(t, s, "never entered")
	enter(t, s, "edit", Edit)
	if got := facts(t, s); got.Task || !got.Editing {
		t.Fatalf("%+v", got)
	}
}

// begin begins work that an update alone waits for; its end is nil where it is
// refused.
func begin(t *testing.T, s *Service) func() {
	t.Helper()
	result, err := s.Work(context.Background(), WorkCommand{})
	if err != nil {
		t.Fatal(err)
	}
	return result.Leave
}

// Only an update waits for the work, and only an update refuses it.
func TestWorkAndTheQuietOfAnUpdateExcludeEachOther(t *testing.T) {
	s := open(t)
	first, second := begin(t, s), begin(t, s)
	if first == nil || second == nil {
		t.Fatal("work over nothing")
	}
	if release := quiet(t, s); release == nil {
		t.Fatal("a drain waited for the work of an update")
	} else {
		if leave := begin(t, s); leave == nil {
			t.Fatal("a drain kept the work out")
		} else {
			leave()
		}
		release()
	}
	first()
	first()
	if asked(t, s) != nil {
		t.Fatal("one end ended both")
	}
	second()
	release := asked(t, s)
	if release == nil {
		t.Fatal("no work is left")
	}
	push(t, s, 2, Snapshot{Update: true})
	if begin(t, s) != nil {
		t.Fatal("work under an update")
	}
	release()
	release()
	// The one that closed the desktop is not the hold.
	leave := begin(t, s)
	if leave == nil {
		t.Fatal("work after the release")
	}
	// Once closed the stop of the connector waits for the work.
	if release = asked(t, s); release == nil {
		t.Fatal("a closed desktop waited for the work")
	}
	leave()
	release()
}
