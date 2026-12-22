package update

import "testing"

func TestProgressIsBoundedMonotonicAndThrottled(t *testing.T) {
	h := available(t, off)
	h.do(Command{Kind: Download})
	download := h.waiting(Transfer)
	report := func(at, received, total int64) bool {
		h.now.Milliseconds, h.effects = at, nil
		h.apply(Report{download.ID, Progress{Transferring, received, total}})
		return len(h.effects) == 1
	}
	for _, step := range []struct {
		at, received, total int64
		published           bool
	}{
		{2_000, -1, 100, false},
		{2_000, 10, 100, true},
		{2_249, 20, 100, false},
		{2_250, 30, 100, true},
		{3_000, 29, 100, false},
		{3_000, 40, 200, false},
		{3_000, 101, 100, false},
		{2_100, 40, 100, true}, // a clock that stepped back is not throttled
		{2_101, 100, 100, true},
	} {
		if got := report(step.at, step.received, step.total); got != step.published {
			t.Errorf("%+v published %v", step, got)
		}
	}
	if (admissible(Progress{Transferring, 0, 0}, 0, 0)) || (admissible(Progress{Transferring, 1, maximumPackageBytes + 1}, 0, 0)) ||
		!(admissible(Progress{Transferring, 0, maximumPackageBytes}, 0, 0)) {
		t.Error("size bounds")
	}
}

func TestProgressAfterTheAnswerIsIgnored(t *testing.T) {
	h := available(t, off)
	h.do(Command{Kind: Download})
	download := h.waiting(Transfer)
	h.answer(Transfer, Staged{packageA})
	before := h.state
	state, out := Reduce(before, h.now, Report{download.ID, Progress{Stage: Verifying}})
	if out.Rejection != NotOutstanding || state.View().Phase != Downloading || len(out.Effects) != 0 {
		t.Fatalf("%+v", out)
	}
}

func TestAnotherCandidateThanTheChosenOneIsFenced(t *testing.T) {
	for _, staged := range []Package{
		{Handle: "stage-a", Version: "2.0.1", BuildID: "build-a"},
		{Handle: "stage-a", Version: "2.0.0", BuildID: "build-b"},
	} {
		h := available(t, off)
		h.do(Command{Kind: Download})
		h.answer(Transfer, Staged{staged})
		h.sent()
		if view := h.state.View(); view.Code != "UPDATE_CANDIDATE_CHANGED" || !view.RecoveryRequired {
			t.Errorf("%+v", view)
		}
	}
}
