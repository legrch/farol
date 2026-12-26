package update

import "testing"

func TestTheTimerRechecksAfterExactlyTheInterval(t *testing.T) {
	h := initialized(t, off, Restored{})
	h.do(Command{Kind: Check})
	h.answer(Discover, foundNone())
	h.now.Milliseconds += RecheckMilliseconds - 1
	h.do(Command{Kind: Check})
	h.sent()
	h.do(Command{Kind: ScheduledCheck})
	h.sent()
	h.now.Milliseconds++
	h.do(Command{Kind: Check})
	h.sent(Discover)
}

// The limit is past the timer's interval, so it alone holds the timer back.
func TestNothingIsAskedBeforeTheEndOfALimit(t *testing.T) {
	const end = 1_000 + 2*RecheckMilliseconds
	limited := Refused{Code: "UPDATE_RATE_LIMITED", RetryAt: end}
	for name, refused := range map[string]func(*harness){
		"search": func(h *harness) {
			h.do(Command{Kind: Check, Manual: true})
			h.answer(Discover, limited)
		},
		"download": func(h *harness) {
			h.do(Command{Kind: Check, Manual: true})
			h.answer(Discover, foundA())
			h.do(Command{Kind: Download})
			h.answer(Transfer, limited)
		},
	} {
		for _, asked := range []Command{{Kind: Check, Manual: true}, {Kind: ManualCheck}, {Kind: Check}, {Kind: ScheduledCheck}} {
			h := initialized(t, off, Restored{})
			refused(h)
			h.now.Milliseconds = end - 1
			before := h.state.View()
			if before.Code != "UPDATE_RATE_LIMITED" || before.RetryAt != end || before.RecoveryRequired {
				t.Fatalf("%s: %+v", name, before)
			}
			h.do(asked)
			h.sent()
			if len(h.done) != 1 || h.done[0].Failed || h.state.View() != before {
				t.Errorf("%s, %s: %+v %+v", name, asked.Kind, h.done, h.state.View())
			}
			h.now.Milliseconds = end
			h.do(asked)
			h.sent(Discover)
		}
	}
}

func TestARefusalThatNamesNoEndLimitsNothing(t *testing.T) {
	h := initialized(t, off, Restored{})
	h.do(Command{Kind: Check, Manual: true})
	h.answer(Discover, Refused{Code: "UPDATE_RATE_LIMITED"})
	if view := h.state.View(); view.RetryAt != 0 {
		t.Fatalf("%+v", view)
	}
	h.do(Command{Kind: Check, Manual: true})
	h.sent(Discover)
}

func TestAnUnreadableClockFailsTheCheckBeforeAnyEffect(t *testing.T) {
	for _, kind := range []CommandKind{Check, ManualCheck, ScheduledCheck} {
		h := initialized(t, auto, Restored{})
		h.now.Read = false
		h.do(Command{Kind: kind, Manual: true})
		h.sent()
		if len(h.done) != 1 || !h.done[0].Failed || h.done[0].Command != kind {
			t.Errorf("%s: %+v", kind, h.done)
		}
		if !h.state.HandoffSafe() {
			t.Errorf("%s left work behind", kind)
		}
	}
}

func TestOnlyAnExistingOptInDownloads(t *testing.T) {
	for _, kind := range []CommandKind{ManualCheck, ScheduledCheck} {
		for _, choice := range []Preference{off, auto, full} {
			h := initialized(t, choice, Restored{})
			h.do(Command{Kind: kind})
			h.answer(Discover, foundA())
			if choice.Enabled {
				h.sent(Transfer)
			} else {
				h.sent()
				// Without an opt-in the timer keeps discovering.
				h.now.Milliseconds += RecheckMilliseconds
				h.do(Command{Kind: ScheduledCheck})
				h.sent(Discover)
			}
		}
	}
}

func TestManualCheckCompletesBeforeTheTransfer(t *testing.T) {
	h := initialized(t, auto, Restored{})
	h.do(Command{Kind: ManualCheck})
	h.answer(Discover, foundA())
	h.sent(Transfer)
	if len(h.done) != 1 || h.done[0].Command != ManualCheck {
		t.Fatalf("%+v", h.done)
	}
}

func TestALostDiscoveryOfAClosingUpdaterIsStillRecorded(t *testing.T) {
	for _, answer := range []Answer{Lost{}, Refused{Code: "UPDATE_OFFLINE"}} {
		h := initialized(t, off, Restored{})
		h.do(Command{Kind: Check, Manual: true})
		h.do(Command{Kind: Close})
		h.answer(Discover, answer)
		want := Checking
		if answer == (Lost{}) {
			want = Failed
		}
		if got := h.state.View().Phase; got != want {
			t.Errorf("%#v: %s", answer, got)
		}
	}
}

func TestAnOptInWithdrawnDuringTheCheckDownloadsNothing(t *testing.T) {
	h := initialized(t, auto, Restored{})
	h.do(Command{Kind: ManualCheck})
	h.do(Command{Kind: SetAutomatic, Enabled: false})
	h.answer(WriteAutomatic, off)
	h.answer(Discover, foundA())
	h.sent()
}

func TestADeferredOfferIsNotDownloadedByTheOptIn(t *testing.T) {
	deferred := foundA()
	deferred.Choices.DeferredVersion = deferred.Version
	for _, kind := range []CommandKind{ManualCheck, ScheduledCheck} {
		h := initialized(t, auto, Restored{})
		h.do(Command{Kind: kind})
		h.answer(Discover, deferred)
		h.sent()
		h.now.Milliseconds += RecheckMilliseconds
		h.do(Command{Kind: ScheduledCheck})
		h.sent(Discover)
	}
}
