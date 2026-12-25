package update

import "testing"

func quit(deadline int64) Command {
	return Command{Kind: ApplyOnQuit, Request: QuitRequest{OrdinaryQuit, deadline}, Eligibility: Eligible}
}

// consented holds a retained package and the separate Quit choice.
func consented(t *testing.T) *harness {
	t.Helper()
	h := start(t, Ports{ReadOnQuit: true, ApplyOnQuit: true})
	h.do(Command{Kind: Initialize})
	h.answer(ReadQuitPreference, Preference{Status: Confirmed, Enabled: true, Scope: OnNormalQuit})
	h.answer(RecoverRetained, Restored{Retained: true, Package: packageA})
	return h
}

func receipt(t *testing.T, h *harness) Receipt {
	t.Helper()
	if len(h.done) == 0 {
		t.Fatal("not settled")
	}
	return h.done[len(h.done)-1].Receipt
}

func TestTheDeadlineIsExclusive(t *testing.T) {
	h := consented(t)
	h.do(quit(1_000))
	h.sent()
	if got := receipt(t, h); got.Code != "UPDATE_QUIT_DEADLINE_EXPIRED" {
		t.Fatal(got)
	}
	h = consented(t)
	h.do(quit(1_001))
	h.sent(ApplyQuitting)
	if got := h.waiting(ApplyQuitting); got.DeadlineAt != 1_001 || got.Package != packageA {
		t.Fatalf("%+v", got)
	}
}

func TestARequestOutsideTheClosedShapeClaimsNothing(t *testing.T) {
	h := consented(t)
	for _, request := range []QuitRequest{{}, {"restart", 2_000}, {OrdinaryQuit, -1}, {OrdinaryQuit, maximumDeadline + 1}} {
		h.do(Command{Kind: ApplyOnQuit, Request: request, Eligibility: Eligible})
		h.sent()
		if got := receipt(t, h); got.Code != "UPDATE_QUIT_REQUEST_INVALID" || h.state.Quit().Status != QuitIdle {
			t.Errorf("%+v: %+v", request, got)
		}
	}
	h.do(quit(maximumDeadline))
	h.sent(ApplyQuitting)
}

func TestEligibilityMustBeAnswered(t *testing.T) {
	for eligibility, code := range map[Eligibility]string{
		Unconfirmed:      "UPDATE_QUIT_ELIGIBILITY_UNCONFIRMED",
		RequiresRelaunch: "UPDATE_QUIT_INSTALL_REQUIRES_RELAUNCH",
	} {
		h := consented(t)
		command := quit(2_000)
		command.Eligibility = eligibility
		h.do(command)
		h.sent()
		if got := receipt(t, h); got.Code != code {
			t.Errorf("%+v", got)
		}
	}
}

func TestConsentAndItsScope(t *testing.T) {
	separate := func(enabled bool) Preference {
		return Preference{Status: Confirmed, Enabled: enabled, Scope: OnNormalQuit}
	}
	for name, test := range map[string]struct {
		automatic, onQuit Preference
		applies           bool
		code              string
	}{
		"neither":              {off, separate(false), false, "UPDATE_QUIT_NOT_OPTED_IN"},
		"download only":        {auto, separate(false), false, "UPDATE_QUIT_NOT_OPTED_IN"},
		"separate choice":      {auto, separate(true), true, ""},
		"unified choice":       {full, separate(false), true, ""},
		"unified off":          {Preference{Status: Confirmed, Scope: DownloadAndInstall}, separate(true), false, "UPDATE_QUIT_NOT_OPTED_IN"},
		"automatic unknown":    {Preference{Status: PreferenceUnknown, Code: "A"}, separate(true), false, "A"},
		"quit choice unusable": {off, Preference{}, false, "UPDATE_QUIT_PREFERENCE_INVALID"},
	} {
		h := start(t, Ports{ReadAutomatic: true, ReadOnQuit: true, ApplyOnQuit: true})
		h.do(Command{Kind: Initialize})
		h.answer(ReadQuitPreference, test.onQuit)
		h.answer(ReadAutomatic, test.automatic)
		h.answer(RecoverRetained, Restored{Retained: true, Package: packageA})
		h.do(quit(2_000))
		if test.applies {
			h.sent(ApplyQuitting)
			continue
		}
		h.sent()
		if got := receipt(t, h); got.Code != test.code {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestOneAttemptAnswersEveryRequest(t *testing.T) {
	h := consented(t)
	h.do(quit(2_000))
	h.do(quit(9_000))
	h.sent()
	if len(h.done) != 0 || h.state.Quit().DeadlineAt != 2_000 {
		t.Fatalf("%+v %+v", h.done, h.state.Quit())
	}
	effect := h.waiting(ApplyQuitting)
	h.answer(ApplyQuitting, Lost{})
	if len(h.done) != 2 || h.done[0].Receipt != h.done[1].Receipt || h.done[0].Receipt.Status != ReceiptUnknown {
		t.Fatalf("%+v", h.done)
	}
	before := h.state.View()
	if state, out := Reduce(h.state, h.now, Reply{effect.ID, Handoff{Status: Accepted}}); out.Rejection != NotOutstanding ||
		state.View() != before {
		t.Fatal("a late answer was applied")
	}
	h.do(quit(9_000))
	h.sent()
	if got := receipt(t, h); got.Status != ReceiptUnknown {
		t.Fatal(got)
	}
}

func TestQuitReadsOnlyAnExactAnswer(t *testing.T) {
	for _, answer := range []Handoff{{Accepted, "A"}, {Blocked, "bad code"}, {Unknown, ""}, {}} {
		h := consented(t)
		h.do(quit(2_000))
		h.answer(ApplyQuitting, answer)
		if got := receipt(t, h); got != (Receipt{ReceiptUnknown, handoffUnknown}) {
			t.Errorf("%+v: %+v", answer, got)
		}
	}
}

func TestAdmissibleIsTheClosedShapeOfAQuit(t *testing.T) {
	for request, want := range map[QuitRequest]bool{
		{OrdinaryQuit, 0}: true, {OrdinaryQuit, maximumDeadline}: true,
		{}: false, {"restart", 1}: false, {OrdinaryQuit, -1}: false, {OrdinaryQuit, maximumDeadline + 1}: false,
	} {
		if request.Admissible() != want {
			t.Errorf("%+v: %t", request, !want)
		}
	}
}
