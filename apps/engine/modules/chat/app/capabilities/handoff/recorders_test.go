package handoff

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

func TestRecorderOpensTheOwnerOrRefuses(t *testing.T) {
	if owner, err := (Recorders{}).Open(nil); err != domain.ErrHandoffInvalid || owner != nil {
		t.Fatal("a missing store opened a recorder", owner, err)
	}
	_, m, p, d := acknowledged(t)
	owner, err := (Recorders{}).Open(m)
	if err != nil || owner == nil {
		t.Fatal("an open store refused", err)
	}
	calls := 0
	confirm := func(context.Context) error {
		calls++
		if m.head.Record.Stage != handoff.Acknowledged {
			t.Fatal("terminal completed before confirmation")
		}
		return nil
	}
	err = owner.ObserveTerminal(context.Background(), terminal(p, d), confirm)
	digest, digestErr := Digest(*m.head.Record)
	if err != nil || calls != 1 || m.head.Record.Stage != handoff.Terminated || digestErr != nil || digest != m.head.Digest {
		t.Fatal("acknowledged publication not terminated", err)
	}
	if err := owner.ObserveTerminal(context.Background(), terminal(p, d), confirm); err != domain.ErrHandoffRefused || calls != 1 {
		t.Fatal("terminal replayed", err)
	}
}
