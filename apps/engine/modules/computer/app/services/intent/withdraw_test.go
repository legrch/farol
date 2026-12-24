package intent_test

import (
	"context"
	"errors"
	"testing"

	intentsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/intent"
)

func TestWithdrawClosesTheCapturedOwnerOnce(t *testing.T) {
	ctx := context.Background()
	w, receipt := admitted(t)
	cmd := intentsvc.WithdrawCommand{OperationID: "withdraw", Receipt: receipt}
	// Withdrawal does not ask for an active fence.
	w.active = false
	if _, err := w.service.Withdraw(ctx, cmd); err != nil || w.logged("active") != 0 {
		t.Fatal(err, w.log)
	}
	w.order(t, "claim", "chat-withdraw")
	w.log = nil
	if _, err := w.service.Withdraw(ctx, cmd); err != nil || len(w.log) != 0 {
		t.Fatal("repeated withdrawal reached a port", err, w.log)
	}
}

func TestWithdrawFailuresStayUnknown(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		change   func(*world, *intentsvc.WithdrawCommand, context.CancelFunc)
		want     string
		poisoned bool
	}{
		"cancelled": {func(_ *world, _ *intentsvc.WithdrawCommand, stop context.CancelFunc) { stop() }, "read_intent_invalid", false},
		"claim": {func(w *world, _ *intentsvc.WithdrawCommand, _ context.CancelFunc) {
			w.fail["claim"] = errors.New("claim")
		}, "claim", false},
		"chat": {func(w *world, _ *intentsvc.WithdrawCommand, _ context.CancelFunc) {
			w.fail["chat-withdraw"] = errors.New("x")
		}, "read_intent_withdrawal_unconfirmed", true},
		"cancel": {func(w *world, _ *intentsvc.WithdrawCommand, stop context.CancelFunc) { w.hooks["chat-withdraw"] = stop }, "read_intent_withdrawal_unconfirmed", true},
	} {
		w, receipt := admitted(t)
		call, stop := context.WithCancel(ctx)
		cmd := intentsvc.WithdrawCommand{OperationID: "withdraw", Receipt: receipt}
		c.change(w, &cmd, stop)
		_, err := w.service.Withdraw(call, cmd)
		stop()
		if outcome(err) != c.want || (w.poisoned != 0) != c.poisoned {
			t.Fatal(name, outcome(err), w.log)
		}
	}
}
