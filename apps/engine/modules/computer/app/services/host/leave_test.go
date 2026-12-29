package host

import (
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
