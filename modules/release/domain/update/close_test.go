package update

import "testing"

func closed(h *harness) int {
	count := 0
	for _, completion := range h.done {
		if completion.Command == Close {
			count++
		}
	}
	return count
}

func TestCloseWaitsForEveryOutstandingOperation(t *testing.T) {
	h := start(t, allPorts())
	h.do(Command{Kind: Initialize})
	h.answer(ReadQuitPreference, Preference{Status: Confirmed, Scope: OnNormalQuit})
	h.answer(ReadAutomatic, off)
	h.answer(RecoverRetained, Restored{})
	h.do(Command{Kind: Check, Manual: true})
	h.answer(Discover, foundA())
	h.answer(ResolveFailure, Done{})
	h.answer(DescribeNotice, Notice{Key: "key"})
	h.do(Command{Kind: Acknowledge, Key: "key"})
	h.do(Command{Kind: SetAutomatic, Enabled: true})
	h.do(Command{Kind: Download})
	h.do(Command{Kind: Close})
	h.sent(CancelPending)
	h.do(Command{Kind: Close})
	h.sent()
	h.answer(MarkSeen, Done{})
	if closed(h) != 0 {
		t.Fatal("closed over a download and a preference write")
	}
	h.answer(Transfer, Lost{})
	if closed(h) != 0 {
		t.Fatal("closed over a preference write")
	}
	h.answer(WriteAutomatic, auto)
	h.sent()
	if closed(h) != 2 {
		t.Fatalf("%+v", h.done)
	}
}

func TestCloseWaitsForAPreferenceWriteAlone(t *testing.T) {
	h := initialized(t, off, Restored{})
	h.do(Command{Kind: SetOnQuit, Enabled: true})
	h.do(Command{Kind: Close})
	if closed(h) != 0 {
		t.Fatal("closed over a preference write")
	}
	h.answer(WriteQuitPreference, Lost{})
	if closed(h) != 1 {
		t.Fatalf("%+v", h.done)
	}
}

func TestAnExpiredNoticeWriteLeavesCloseUnconfirmed(t *testing.T) {
	h := start(t, Ports{Notice: true, NoticeSeen: true})
	h.do(Command{Kind: Initialize})
	h.answer(RecoverRetained, Restored{Retained: true, Package: packageA})
	h.answer(DescribeNotice, Notice{Key: "key"})
	h.do(Command{Kind: Acknowledge, Key: "key"})
	h.answer(MarkSeen, Expired{})
	for range 2 {
		h.do(Command{Kind: Close})
		if len(h.done) != 1 || !h.done[0].Failed || h.done[0].Code != noticeUnknown {
			t.Fatalf("%+v", h.done)
		}
	}
}

func TestCloseWaitsForANoticeWriteAlone(t *testing.T) {
	h := start(t, Ports{Notice: true, NoticeSeen: true})
	h.do(Command{Kind: Initialize})
	h.answer(RecoverRetained, Restored{Retained: true, Package: packageA})
	h.answer(DescribeNotice, Notice{Key: "key"})
	h.do(Command{Kind: Acknowledge, Key: "key"})
	h.do(Command{Kind: Close})
	if closed(h) != 0 {
		t.Fatal("closed over a notice write")
	}
	h.answer(MarkSeen, Done{})
	if closed(h) != 1 {
		t.Fatalf("%+v", h.done)
	}
}
