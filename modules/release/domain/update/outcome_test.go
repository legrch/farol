package update

import "testing"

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

// Carried over from TypeScript: a fenced discovery failure whose publication
// fails is replaced by an unfenced check failure.
func TestDiscoveryFenceIsOnlyAsGoodAsItsPublication(t *testing.T) {
	h := initialized(t, off, Restored{})
	h.do(Command{Kind: Check, Manual: true})
	effect := h.waiting(Discover)
	state, out := Reduce(h.state, h.now, Reply{effect.ID, Refused{Code: "UPDATE_STATE_UNREADABLE", Recovery: Required}})
	state, _ = Reduce(state, h.now, Reply{out.Effects[0].ID, Lost{}})
	if view := state.View(); view.Code != "UPDATE_CHECK_FAILED" || view.RecoveryRequired {
		t.Fatalf("%+v", view)
	}
}

// Carried over from TypeScript: these ports are believed when they say an
// unknown code needs no recovery, or say nothing on an idle import.
func TestUnknownCodesThatStillFollowTheRefusal(t *testing.T) {
	h := initialized(t, off, Restored{})
	h.do(Command{Kind: PrepareLocal})
	h.answer(Import, Refused{Code: "UPDATE_STAGING_OUTCOME_UNKNOWN"})
	if h.state.View().RecoveryRequired {
		t.Error("idle import refusal is fenced now: update the report of differences")
	}
	for _, kind := range []CommandKind{Skip, Later} {
		h = available(t, off)
		h.do(Command{Kind: kind})
		effect := h.latest()
		h.answer(effect.Kind, Refused{"UPDATE_WRITE_OUTCOME_UNKNOWN", NotRequired})
		if h.state.View().RecoveryRequired {
			t.Errorf("%s refusal is fenced now: update the report of differences", kind)
		}
	}
	h = start(t, Ports{})
	h.do(Command{Kind: Initialize})
	h.answer(RecoverRetained, Refused{"UPDATE_STAGING_OUTCOME_UNKNOWN", NotRequired})
	if h.state.View().RecoveryRequired {
		t.Error("recovery refusal is fenced now: update the report of differences")
	}
}
