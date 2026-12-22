package update

import "testing"

func noticed(t *testing.T) *harness {
	t.Helper()
	h := start(t, Ports{Notice: true, NoticeSeen: true})
	h.do(Command{Kind: Initialize})
	h.answer(RecoverRetained, Restored{Retained: true, Package: packageA})
	h.answer(DescribeNotice, Notice{Key: "key"})
	return h
}

func TestAnUnconfirmedNoticeWriteIsNeverRepeated(t *testing.T) {
	for name, answer := range map[string]Answer{"lost": Lost{}, "expired": Expired{}, "refused": Refused{Code: "UPDATE_X"}} {
		h := noticed(t)
		h.do(Command{Kind: Acknowledge, Key: "key"})
		h.answer(MarkSeen, answer)
		notice := h.state.View().Notice
		if notice.Seen || notice.BlockedBy == "" || h.state.HandoffSafe() {
			t.Errorf("%s: %+v", name, notice)
		}
		h.do(Command{Kind: Acknowledge, Key: "key"})
		h.sent()
	}
}

func TestOneAcknowledgementAtATimeMarksTheCurrentNotice(t *testing.T) {
	h := noticed(t)
	h.do(Command{Kind: Acknowledge, Key: "other"})
	h.sent()
	h.do(Command{Kind: Acknowledge, Key: "key"})
	h.sent(MarkSeen)
	h.do(Command{Kind: Acknowledge, Key: "key"})
	h.sent()
	h.do(Command{Kind: Restart})
	h.sent(Apply)
	h.answer(MarkSeen, Done{})
	if view := h.state.View(); view.Phase != Applying || view.Noticed {
		t.Fatalf("the earlier phase was restored: %+v", view)
	}
}

func TestAFailedAnnouncementSendsNothing(t *testing.T) {
	h := ready(t, off)
	state, out := Reduce(h.state, h.now, Command{Call: 9, Kind: Restart})
	state, out = Reduce(state, h.now, Reply{out.Effects[0].ID, Lost{}})
	if len(out.Effects) != 1 || out.Effects[0].Kind != Publish || out.Effects[0].View.Phase != Ready {
		t.Fatalf("%+v", out.Effects)
	}
	_, out = Reduce(state, h.now, Reply{out.Effects[0].ID, Lost{}})
	if len(out.Effects) != 0 || len(out.Completed) != 1 || !out.Completed[0].Failed {
		t.Fatalf("%+v", out)
	}
}
