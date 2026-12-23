package connector

import "testing"

func TestDrainResumesLikeTheDesktop(t *testing.T) {
	answers(t, "drain", func(t *testing.T, input struct {
		Drain
		Current Restorable `json:"current"`
	}) any {
		return map[string]any{"resumes": input.Resumes(input.Current)}
	})
}

func TestQuietNeedsNothingRunningOrPending(t *testing.T) {
	for _, row := range []struct {
		work  Work
		quiet bool
	}{
		{Work{}, true},
		{Work{Running: true}, true},
		{Work{Task: true}, true},
		{Work{Running: true, Task: true}, false},
		{Work{PendingEdit: true}, false},
		{Work{Slot: true}, false},
		{Work{Editing: true}, false},
		{Work{Starting: true}, false},
		{Work{Authority: true}, false},
		{Work{Agent: true}, false},
	} {
		if row.work.Quiet() != row.quiet {
			t.Errorf("%+v", row.work)
		}
	}
}
