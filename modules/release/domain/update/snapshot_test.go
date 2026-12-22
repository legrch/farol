package update

import "testing"

func TestViewProjectsOnlyTheChoicesItReads(t *testing.T) {
	if view := New(Ports{}).View(); view.Automatic.Status != "" || view.OnQuit.Status != "" || view.Phase != Idle {
		t.Fatalf("%+v", view)
	}
	view := New(allPorts()).View()
	if view.Automatic.Code != "UPDATE_AUTOMATIC_PREFERENCE_NOT_LOADED" || view.OnQuit.Code != "UPDATE_QUIT_PREFERENCE_NOT_LOADED" {
		t.Fatalf("%+v", view)
	}
}

func TestAViewIsACopy(t *testing.T) {
	h := ready(t, off)
	view := h.state.View()
	view.Version, view.Automatic.Enabled = "9.9.9", true
	if again := h.state.View(); again.Version != "2.0.0" || again.Automatic.Enabled {
		t.Fatalf("%+v", again)
	}
}

func TestHandoffIsSafeOnlyWhenQuiet(t *testing.T) {
	if New(Ports{}).HandoffSafe() {
		t.Fatal("before initialize")
	}
	h := ready(t, off)
	if !h.state.HandoffSafe() {
		t.Fatal("quiet ready")
	}
	h.do(Command{Kind: Restart})
	if h.state.HandoffSafe() {
		t.Fatal("applying")
	}
	h.answer(Apply, Handoff{Blocked, "UPDATE_WORK_PENDING"})
	if h.state.HandoffSafe() {
		t.Fatal("blocked")
	}
}
