package host

import (
	"reflect"
	"testing"
)

func TestBeforeTheFirstPushEveryAnswerIsTheCarefulOne(t *testing.T) {
	s := New(Dependencies{})
	careful := FactsResult{Closed: true, Configuring: true, Editing: true, Task: true}
	if got := facts(t, s); !reflect.DeepEqual(got, careful) {
		t.Fatalf("%+v", got)
	}
	if entered := enter(t, s, "one", ChatTask); entered != Closed {
		t.Fatal(entered)
	}
	if quiet(t, s) != nil {
		t.Fatal("quiet over an unknown desktop")
	}
	// A counter of zero is a first push too.
	if !push(t, s, 0, Snapshot{}) || facts(t, s).Closed {
		t.Fatal(facts(t, s))
	}
}
