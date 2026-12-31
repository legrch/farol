package operation

import (
	"testing"

	chatread "github.com/legrch/farol/apps/engine/modules/chat/app/services/read"
	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
)

func TestTheReadOwnerGetsTheOneSender(t *testing.T) {
	var parts chatread.Dependencies
	sender := new(turnsvc.Service)
	ConnectRead(&parts, nil, sender)
	if parts.Sender != (turnSender{Sender: sender}) {
		t.Fatal(parts.Sender)
	}
}
