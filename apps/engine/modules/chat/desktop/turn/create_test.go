package turn

import (
	"context"
	"testing"

	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
)

func TestCreateRefusesAnUnusableOperationAndKeepsTheAdmittedBinding(t *testing.T) {
	f := newChatFixture(t)
	if out, err := f.ingress.create(context.Background(), " ", chatInput(false)); out != nil || err != turnsvc.ErrOperationRefused || f.retained() != 0 || len(f.journal.entries) != 0 {
		t.Fatal(out, err)
	}
	h, err := f.ingress.create(context.Background(), "admitted", chatInput(false))
	if err != nil || h.Binding.OperationId != "admitted" || h.Binding.SessionId != "session" || h.Binding.OwnerId != "owner" || f.retained() != 1 {
		t.Fatal(h, err)
	}
}
