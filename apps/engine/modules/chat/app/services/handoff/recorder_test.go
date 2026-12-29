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
	if err := owner.ObserveTerminal(context.Background(), terminal(p, d), confirm); err != Refused || calls != 1 {
		t.Fatal("terminal replayed", err)
	}
}

func TestRecorderCompletesDespiteCancellationAfterConfirmation(t *testing.T) {
	_, m, p, d := acknowledged(t)
	recorder, err := (Recorder{}).Open(m)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctx = context.WithValue(ctx, cancelKey{}, context.CancelFunc(cancel))
	m.fault = "cancel"
	err = recorder.ObserveTerminal(ctx, terminal(p, d), func(context.Context) error { return nil })
	if err != nil || ctx.Err() != context.Canceled || m.fenced || m.finalized != 1 || m.abandoned != 0 || m.head.Record.Stage != handoff.Terminated {
		t.Fatal("late cancellation interrupted the confirmed reply", err, m.fenced, m.finalized, m.abandoned)
	}
}
