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
	head, err := owner.ObserveTerminal(context.Background(), terminal(p, d))
	if err != nil || m.head.Record.Stage != port.HandoffTerminated || head != m.head.Digest {
		t.Fatal("acknowledged publication not terminated at its returned head", err)
	}
	if head, err := owner.ObserveTerminal(context.Background(), terminal(p, d)); err != Refused || head != ([32]byte{}) {
		t.Fatal("terminal replayed", err)
	}
}
