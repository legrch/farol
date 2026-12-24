package install

import "testing"

func TestKnownNoEffect(t *testing.T) {
	for _, tc := range []struct {
		outcome MoveOutcome
		want    bool
	}{
		{MoveOutcome{Failure: true}, true},
		{MoveOutcome{Failure: true, Canceled: true}, true},
		{MoveOutcome{Failure: true, Uncertain: true}, false},
		// An uncertain Failure outranks the cancellation beside it.
		{MoveOutcome{Failure: true, Uncertain: true, Canceled: true}, false},
		{MoveOutcome{Canceled: true}, true},
		{MoveOutcome{}, false},
		{MoveOutcome{Uncertain: true}, false},
		{MoveOutcome{Uncertain: true, Canceled: true}, true},
	} {
		if got := KnownNoEffect(tc.outcome); got != tc.want {
			t.Fatalf("%+v: known no effect = %t, want %t", tc.outcome, got, tc.want)
		}
	}
}
