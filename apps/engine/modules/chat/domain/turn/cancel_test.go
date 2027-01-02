package turn

import "testing"

func TestCancellationNeedsTheAdmissionAndAClosedAnswer(t *testing.T) {
	for _, result := range []CancelResult{CancelUnknown, CancelConfirmed} {
		if !(Cancellation{
			TaskID: "a",
			TurnID: "t",
			Result: result,
		}).Valid() {
			t.Fatal(result)
		}
	}
	for _, bad := range []Cancellation{
		{TaskID: "a", Result: CancelConfirmed},
		{TurnID: "t", Result: CancelUnknown},
		{TaskID: "a", TurnID: "t", Result: "retry"},
	} {
		if bad.Valid() {
			t.Fatal(bad)
		}
	}
}
