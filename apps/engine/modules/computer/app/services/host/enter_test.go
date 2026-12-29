package host

import "testing"

// The answer to an entry may be lost: asked again it is the same entry, even
// after admission closed.
func TestTheSameOperationIsTheSameEntry(t *testing.T) {
	s := open(t)
	for range 2 {
		if got := enter(t, s, "one", ChatTask); got != Entered {
			t.Fatal(got)
		}
	}
	if got := enter(t, s, "one", Edit); got != Conflict {
		t.Fatal(got)
	}
	push(t, s, 2, Snapshot{Quit: true})
	if got := enter(t, s, "one", ChatTask); got != Entered {
		t.Fatal(got)
	}
	if got := enter(t, s, "two", ChatTask); got != Closed {
		t.Fatal(got)
	}
	leave(t, s, "one")
	if facts(t, s).Task {
		t.Fatal("entered twice")
	}
}

func TestNothingEntersWhileAQuietStands(t *testing.T) {
	s := open(t)
	first, second := quiet(t, s), quiet(t, s)
	for _, kind := range []Kind{ChatTask, CodexTask, Edit} {
		if got := enter(t, s, "one", kind); got != Busy {
			t.Fatal(got)
		}
	}
	if got := facts(t, s); got.Task || got.Editing {
		t.Fatalf("a busy entry entered: %+v", got)
	}
	first()
	first()
	if got := enter(t, s, "one", ChatTask); got != Busy {
		t.Fatal("one release ended two quiets", got)
	}
	second()
	if got := enter(t, s, "one", ChatTask); got != Entered {
		t.Fatal(got)
	}
}
