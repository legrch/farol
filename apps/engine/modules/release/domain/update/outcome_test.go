package update

import (
	"reflect"
	"testing"
)

func TestALostAnswerIsUnknownAndNeverSentAgain(t *testing.T) {
	cases := map[string]struct {
		machine func() *harness
		command Command
		effect  EffectKind
		code    string
	}{
		"download": {func() *harness { return available(t, off) }, Command{Kind: Download}, Transfer, "UPDATE_STAGING_OUTCOME_UNKNOWN"},
		"skip":     {func() *harness { return available(t, off) }, Command{Kind: Skip}, SkipBuild, "UPDATE_SKIP_OUTCOME_UNKNOWN"},
		"later":    {func() *harness { return available(t, off) }, Command{Kind: Later}, DeferBuild, "UPDATE_LATER_OUTCOME_UNKNOWN"},
		"import":   {func() *harness { return initialized(t, off, Restored{}) }, Command{Kind: PrepareLocal}, Import, "UPDATE_LOCAL_IMPORT_UNKNOWN"},
		"restart":  {func() *harness { return ready(t, off) }, Command{Kind: Restart}, Apply, handoffUnknown},
		"restore": {
			func() *harness { return initialized(t, off, Restored{RecoveryVersion: "2.0.0"}) },
			Command{Kind: Restore, Action: Recover}, RestorePrevious, handoffUnknown,
		},
	}
	for name, test := range cases {
		h := test.machine()
		h.do(test.command)
		h.answer(test.effect, Lost{})
		if view := h.state.View(); view.Phase != Failed || view.Code != test.code || !view.RecoveryRequired || view.RollbackVersion != "" {
			t.Errorf("%s: %+v", name, view)
		}
		for _, again := range []Command{
			test.command, {Kind: Check, Manual: true}, {Kind: ScheduledCheck}, {Kind: Download}, {Kind: Restart},
			{Kind: ConfirmRestart, Version: "2.0.0"}, {Kind: PrepareLocal}, {Kind: Restore, Action: Rollback},
		} {
			h.do(again)
			h.sent()
		}
	}
}

// A lost discovery staged nothing: a later check is allowed.
func TestALostDiscoveryFencesNothing(t *testing.T) {
	h := initialized(t, off, Restored{RollbackVersion: "1.0.0"})
	h.do(Command{Kind: Check, Manual: true})
	h.answer(Discover, Lost{})
	if view := h.state.View(); view.Code != "UPDATE_CHECK_FAILED" || view.RecoveryRequired || view.RollbackVersion != "" {
		t.Fatalf("%+v", view)
	}
	h.do(Command{Kind: Check, Manual: true})
	h.sent(Discover)
}

// losing answers one effect and loses the publications that follow it, and
// returns how many there were.
func (h *harness) losing(kind EffectKind, answer Answer, lost int) (publications int) {
	h.t.Helper()
	h.holding = true
	h.answer(kind, answer)
	for len(h.held) > 0 && h.latest().Kind == Publish {
		publications++
		reply := Answer(Done{})
		if publications <= lost {
			reply = Lost{}
		}
		effect := h.held[len(h.held)-1]
		h.held = h.held[:len(h.held)-1]
		h.apply(Reply{effect.ID, reply})
	}
	h.holding = false
	return publications
}

// sendsNothingAgain tries every command that could stage or dispatch an update.
func (h *harness) sendsNothingAgain() {
	h.t.Helper()
	h.now.Milliseconds += RecheckMilliseconds
	for _, command := range []Command{
		{Kind: Check, Manual: true}, {Kind: ManualCheck}, {Kind: ScheduledCheck}, {Kind: Download}, {Kind: Skip},
		{Kind: Later}, {Kind: PrepareLocal}, {Kind: PrepareLocal, Replacing: true, BuildID: "build-a"}, {Kind: Restart},
		{Kind: ConfirmRestart, Version: "2.0.0"}, {Kind: Restore, Action: Recover}, {Kind: Restore, Action: Rollback},
	} {
		h.do(command)
		h.sent()
	}
}

func TestALostPublicationKeepsAFencedResult(t *testing.T) {
	downloading := func() *harness {
		h := available(t, off)
		h.do(Command{Kind: Download})
		return h
	}
	retaining := func() *harness {
		h := downloading()
		h.answer(Transfer, Staged{packageA})
		return h
	}
	commanded := func(h *harness, command Command) *harness {
		h.do(command)
		return h
	}
	cases := map[string]struct {
		machine func() *harness
		effect  EffectKind
		answer  Answer
		code    string
	}{
		"discovery": {
			func() *harness { return commanded(initialized(t, off, Restored{}), Command{Kind: Check, Manual: true}) },
			Discover, Refused{Code: "UPDATE_STATE_UNREADABLE", Recovery: Required}, "UPDATE_STATE_UNREADABLE",
		},
		"download": {downloading, Transfer, Refused{Code: "UPDATE_DOWNLOAD_STAGE_CHANGED", Recovery: NotRequired}, "UPDATE_DOWNLOAD_STAGE_CHANGED"},
		"mismatch": {downloading, Transfer, Staged{packageB}, candidateChangedCode},
		"retention": {
			retaining, Retain, Refused{Code: "UPDATE_DISK_FULL", Recovery: Required}, "UPDATE_DISK_FULL",
		},
		"import": {
			func() *harness { return commanded(initialized(t, off, Restored{}), Command{Kind: PrepareLocal}) },
			Import, Refused{Code: "UPDATE_STATE_UNREADABLE", Recovery: Required}, "UPDATE_STATE_UNREADABLE",
		},
		"skip": {
			func() *harness { return commanded(available(t, off), Command{Kind: Skip}) },
			SkipBuild, Refused{Code: "UPDATE_STATE_UNREADABLE"}, "UPDATE_STATE_UNREADABLE",
		},
		"later": {
			func() *harness { return commanded(available(t, off), Command{Kind: Later}) },
			DeferBuild, Refused{Code: "UPDATE_STATE_UNREADABLE"}, "UPDATE_STATE_UNREADABLE",
		},
		"restart": {
			func() *harness { return commanded(ready(t, off), Command{Kind: Restart}) },
			Apply, Handoff{Unknown, "UPDATE_HELPER_GONE"}, "UPDATE_HELPER_GONE",
		},
		"restore": {
			func() *harness {
				h := initialized(t, off, Restored{RecoveryVersion: "2.0.0"})
				return commanded(h, Command{Kind: Restore, Action: Recover})
			},
			RestorePrevious, Handoff{Unknown, "UPDATE_HELPER_GONE"}, "UPDATE_HELPER_GONE",
		},
	}
	for name, test := range cases {
		// The publication is sent once more; losing that one too fails the command.
		for lost := 1; lost <= 2; lost++ {
			h := test.machine()
			if got := h.losing(test.effect, test.answer, lost); got != 2 {
				t.Fatalf("%s: %d publications", name, got)
			}
			if view := h.state.View(); view.Phase != Failed || view.Code != test.code || !view.RecoveryRequired {
				t.Fatalf("%s, %d lost: %+v", name, lost, view)
			}
			if len(h.done) != 1 || h.done[0].Failed != (lost == 2) || h.state.lane.busy {
				t.Fatalf("%s, %d lost: %+v", name, lost, h.done)
			}
			h.sendsNothingAgain()
		}
	}
}

func TestALostPublicationOfAnUnfencedResultIsAFailedCheck(t *testing.T) {
	for _, answer := range []Answer{foundA(), Found{}, Refused{Code: "UPDATE_OFFLINE"}} {
		h := initialized(t, off, Restored{})
		h.do(Command{Kind: Check, Manual: true})
		h.losing(Discover, answer, 1)
		if view := h.state.View(); view.Code != "UPDATE_CHECK_FAILED" || view.RecoveryRequired {
			t.Fatalf("%#v: %+v", answer, view)
		}
		h.do(Command{Kind: Check, Manual: true})
		h.sent(Discover)
	}
}

func TestAnUnknownCodeFencesWhateverTheFlagSays(t *testing.T) {
	const code = "UPDATE_WRITE_OUTCOME_UNKNOWN"
	for _, recovery := range []Requirement{Unstated, NotRequired, Required} {
		refused := Refused{Code: code, Recovery: recovery}
		machines := map[string]func() *harness{
			"idle import": func() *harness {
				h := initialized(t, off, Restored{})
				h.do(Command{Kind: PrepareLocal})
				h.answer(Import, refused)
				return h
			},
			"replacing import": func() *harness {
				h := ready(t, off)
				h.do(Command{Kind: PrepareLocal, Replacing: true, BuildID: "build-a"})
				h.answer(Import, refused)
				return h
			},
			"skip": func() *harness {
				h := available(t, off)
				h.do(Command{Kind: Skip})
				h.answer(SkipBuild, refused)
				return h
			},
			"later": func() *harness {
				h := available(t, off)
				h.do(Command{Kind: Later})
				h.answer(DeferBuild, refused)
				return h
			},
			"recovery": func() *harness {
				h := start(t, Ports{PrepareLocal: true})
				h.do(Command{Kind: Initialize})
				h.answer(RecoverRetained, refused)
				return h
			},
		}
		for name, machine := range machines {
			h := machine()
			if view := h.state.View(); view.Phase != Failed || view.Code != code || !view.RecoveryRequired || view.RollbackVersion != "" {
				t.Fatalf("%s, flag %d: %+v", name, recovery, view)
			}
			h.sendsNothingAgain()
		}
	}
}

// unaskedDownload is an unasked transfer that waits for its performer.
func unaskedDownload(t *testing.T) *harness {
	t.Helper()
	h := initialized(t, auto, Restored{})
	h.do(Command{Kind: ScheduledCheck})
	h.answer(Discover, foundA())
	return h
}

// unaskedInstall is an unasked apply that waits for its performer, over a package
// an earlier one found blocked.
func unaskedInstall(t *testing.T) *harness {
	t.Helper()
	h := ready(t, full)
	h.do(Command{Kind: ScheduledCheck})
	h.answer(Apply, Handoff{Blocked, "UPDATE_WORK_PENDING"})
	h.do(Command{Kind: ScheduledCheck})
	return h
}

func TestAWithdrawnChoiceStopsAnUnaskedEffectAsItLeaves(t *testing.T) {
	for name, tc := range map[string]struct {
		machine func(*testing.T) *harness
		kind    EffectKind
		writing CommandKind
		phase   Phase
		blocked string
	}{
		"download":                  {unaskedDownload, Transfer, SetAutomatic, Available, ""},
		"download, the Quit choice": {unaskedDownload, Transfer, SetOnQuit, Available, ""},
		// The automatic choice cannot be written while the view is applying.
		"install": {unaskedInstall, Apply, SetOnQuit, Ready, "UPDATE_WORK_PENDING"},
	} {
		h := tc.machine(t)
		effect := h.waiting(tc.kind)
		if out := h.apply(Leaving{effect.ID}); out.Withdrawn || out.Rejection != Applied || len(out.Effects) != 0 {
			t.Fatalf("%s: stopped with its consent: %+v", name, out)
		}
		h.do(Command{Kind: tc.writing})
		if out := h.apply(Leaving{effect.ID}); !out.Withdrawn || out.Rejection != Applied {
			t.Fatalf("%s: %+v", name, out)
		}
		if view := h.state.View(); view.Phase != tc.phase || view.BlockedBy != tc.blocked || h.state.lane.busy {
			t.Errorf("%s: %+v", name, view)
		}
		for _, completion := range h.done {
			if completion.Failed {
				t.Errorf("%s: a withdrawal failed %s", name, completion.Command)
			}
		}
		if _, out := Reduce(h.state, h.now, Reply{effect.ID, Lost{}}); out.Rejection != NotOutstanding {
			t.Errorf("%s: a withdrawn effect is still outstanding", name)
		}
	}
}

func TestOnlyAnUnaskedTransferOrApplyIsWithdrawn(t *testing.T) {
	for name, tc := range map[string]struct {
		machine func() *harness
		kind    EffectKind
	}{
		"asked download": {func() *harness {
			h := available(t, auto)
			h.do(Command{Kind: Download})
			return h
		}, Transfer},
		"asked restart": {func() *harness {
			h := ready(t, full)
			h.do(Command{Kind: Restart})
			return h
		}, Apply},
		"retention": {func() *harness {
			h := unaskedDownload(t)
			h.answer(Transfer, Staged{packageA})
			return h
		}, Retain},
	} {
		h := tc.machine()
		effect := h.waiting(tc.kind)
		h.do(Command{Kind: SetOnQuit})
		write := h.waiting(WriteQuitPreference)
		for _, id := range []uint64{effect.ID, write.ID} {
			before := h.state
			state, out := Reduce(before, h.now, Leaving{id})
			if out.Withdrawn || out.Rejection != Applied || len(out.Effects) != 0 || !reflect.DeepEqual(state, before) {
				t.Errorf("%s: %+v", name, out)
			}
		}
		for _, id := range []uint64{0, write.ID + 100} {
			if _, out := Reduce(h.state, h.now, Leaving{id}); out.Rejection != NotOutstanding || out.Withdrawn {
				t.Errorf("%s: %d: %+v", name, id, out)
			}
		}
	}
}
