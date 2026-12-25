package handoff

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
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
	step, err := owner.ObserveTerminal(context.Background(), terminal(p, d))
	if err != nil || step == nil || m.head.Record.Stage != handoff.Acknowledged {
		t.Fatal("the terminal was not held back as provisional", err)
	}
	if head, err := step.Finalize(context.Background()); err != nil || head.Record.Stage != handoff.Terminated || head.Digest != m.head.Digest {
		t.Fatal("acknowledged publication not terminated", err)
	}
	if step, err := owner.ObserveTerminal(context.Background(), terminal(p, d)); step != nil || err != Refused {
		t.Fatal("terminal replayed", err)
	}
}
