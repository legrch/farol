package session

import "testing"

func TestAdmissionConflictsNameTheFirstDifference(t *testing.T) {
	admitted := Admission{Binding{TaskID: "t"}, 1, Request{"o", CanonicalHistory, "b"}}
	asked := admitted
	for _, step := range []struct {
		change func()
		want   Conflict
	}{
		{func() {}, ""},
		{func() { asked.Request.OperationID = "x" }, RequestConflict},
		{func() { asked.SourceEpoch = 2 }, EpochConflict},
		{func() { asked.Binding.Mode = "x" }, BindingConflict},
	} {
		step.change()
		if got := admitted.Conflict(asked); got != step.want {
			t.Errorf("%q want %q", got, step.want)
		}
	}
}
