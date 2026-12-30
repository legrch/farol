package intent

import (
	"context"
	"testing"
)

func TestFixtureReadsOneService(t *testing.T) {
	w := newWorld(t)
	if w.service.chat != (chatFake{w, "attached"}) || w.service.shared == nil {
		t.Fatal("Chat owners")
	}
	if _, ok := w.service.captured["admit"]; ok {
		t.Fatal("preview before admission")
	}
	out, err := w.service.Admit(context.Background(), admitCommand("admit"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := w.service.lookup(out.Receipt)
	if err != nil || p.account != nil || p.accountReceipt != nil || p.modelCapture != nil {
		t.Fatal(err)
	}
	clock := &clockFake{w}
	FixtureOf(w.service).SetApprovals(clock)
	if w.service.approvals != clock {
		t.Fatal("approval clock not replaced")
	}
}
