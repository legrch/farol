package update

import "testing"

func TestSkipSendsTheChosenBuildAndForgetsIt(t *testing.T) {
	h := available(t, off)
	h.do(Command{Kind: Skip})
	h.sent(SkipBuild)
	if got := h.waiting(SkipBuild).BuildID; got != "build-a" {
		t.Fatal(got)
	}
	h.now.Milliseconds = 5_000
	h.answer(SkipBuild, Done{})
	if view := h.state.View(); view.Phase != Idle || view.CheckedAt != 5_000 {
		t.Fatalf("%+v", view)
	}
	h.do(Command{Kind: Download})
	h.sent()
}

func TestAnUnreadableClockAfterSkipIsUnknown(t *testing.T) {
	h := available(t, off)
	h.do(Command{Kind: Skip})
	h.now.Read = false
	h.answer(SkipBuild, Done{})
	if view := h.state.View(); view.Code != "UPDATE_SKIP_OUTCOME_UNKNOWN" || !view.RecoveryRequired {
		t.Fatalf("%+v", view)
	}
}

func TestLaterStopsTheAutomaticDownloadAndInstall(t *testing.T) {
	h := available(t, off)
	h.do(Command{Kind: Later})
	h.sent(DeferBuild)
	h.answer(DeferBuild, Done{})
	if !h.state.View().Deferred {
		t.Fatal("not deferred")
	}
	h.do(Command{Kind: SetAutomatic, Enabled: true, Scope: DownloadAndInstall})
	h.answer(WriteAutomatic, full)
	h.sent()
	h.do(Command{Kind: ScheduledCheck})
	h.sent()

	h = ready(t, full)
	h.do(Command{Kind: Later})
	h.sent()
	h.do(Command{Kind: ScheduledCheck})
	h.sent()
	h.do(Command{Kind: Restart})
	h.sent(Apply)
}
