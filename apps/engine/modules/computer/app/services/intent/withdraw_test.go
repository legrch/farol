package intent_test

import (
	"context"
	"errors"
	"testing"

	intentsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/intent"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/intent"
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
		"refused": {func(w *world, _ *intentsvc.WithdrawCommand, _ context.CancelFunc) {
			w.fail["chat-withdraw"] = intent.Refusal("CHAT_LIFECYCLE_BUSY")
		}, "refused CHAT_LIFECYCLE_BUSY", false},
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

// Nothing is begun by a refusal, so the same preview is withdrawn later.
func TestARefusedWithdrawalMayBeAskedAgain(t *testing.T) {
	w, receipt := admitted(t)
	w.fail["chat-withdraw"] = intent.Refusal("CHAT_LIFECYCLE_BUSY")
	if _, err := w.service.Withdraw(context.Background(), intentsvc.WithdrawCommand{OperationID: "first", Receipt: receipt}); err == nil {
		t.Fatal("a refusal was answered as done")
	}
	delete(w.fail, "chat-withdraw")
	if _, err := w.service.Withdraw(context.Background(), intentsvc.WithdrawCommand{OperationID: "second", Receipt: receipt}); err != nil {
		t.Fatal(err)
	}
}

func TestACallerThatLeavesDoesNotMakeAWithdrawalUnknown(t *testing.T) {
	w, receipt := admitted(t)
	ctx, leave := context.WithCancel(context.Background())
	w.hooks["chat-withdraw"] = leave
	if _, err := w.service.Withdraw(ctx, intentsvc.WithdrawCommand{OperationID: "withdraw", Receipt: receipt}); err != nil || w.poisoned != 0 {
		t.Fatal(err, w.log)
	}
	// The next question about it is answered from the record.
	w.log = nil
	if _, err := w.service.Withdraw(context.Background(), intentsvc.WithdrawCommand{OperationID: "again", Receipt: receipt}); err != nil || len(w.log) != 0 {
		t.Fatal(err, w.log)
	}
}
