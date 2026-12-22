package intent_test

import (
	"context"
	"testing"

	intentsvc "github.com/legrch/farol/modules/computer/app/services/intent"
)

func TestFixtureReadsOneService(t *testing.T) {
	w := newWorld(t)
	fixture := intentsvc.FixtureOf(w.service)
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
	if err != nil || p.Account() != nil || p.Approved() != nil || p.Revoked() || p.Capture() != nil {
		t.Fatal(err)
	}
	account := &accountFake{w: w}
	p.SetAccount(account)
	if p.Account() != account {
		t.Fatal("account not replaced")
	}
	fixture.SetApprovals(clockFake{w})
}
