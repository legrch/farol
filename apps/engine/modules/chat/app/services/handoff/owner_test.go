package handoff

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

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
