package handoff

import (
	"context"
	"testing"

	"github.com/legrch/farol/modules/chat/app/port"
)

func TestRecorderOpensTheOwnerOrRefuses(t *testing.T) {
	if owner, err := (Recorder{}).Open(nil); err != Invalid || owner != nil {
		t.Fatal("a missing store opened a recorder", owner, err)
	}
	_, m, p, d := acknowledged(t)
	owner, err := (Recorder{}).Open(m)
	if err != nil || owner == nil {
		t.Fatal("an open store refused", err)
	}
	if err := owner.ObserveTerminal(context.Background(), terminal(p, d)); err != nil || m.head.Record.Stage != port.HandoffTerminated {
		t.Fatal("acknowledged publication not terminated", err)
	}
	if err := owner.ObserveTerminal(context.Background(), terminal(p, d)); err != Refused {
		t.Fatal("terminal replayed", err)
	}
}
