package intent

import (
	"context"
	"testing"
)

func TestFixtureReadsOneService(t *testing.T) {
	w := newWorld(t)
	fixture := FixtureOf(w.service)
	if fixture.Chat() != (chatFake{w, "attached"}) || !fixture.Shared() {
		t.Fatal("Chat owners")
	}
	if _, ok := fixture.Lookup("admit"); ok {
		t.Fatal("preview before admission")
	}
	out, err := w.service.Admit(context.Background(), admitCommand("admit"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := fixture.Captured(out.Receipt)
	if err != nil || p.Account() != nil || p.Approved() != nil || p.Capture() != nil {
		t.Fatal(err)
	}
	fixture.SetApprovals(clockFake{w})
}
