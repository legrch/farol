package intent

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

func TestWithdrawClosesTheCapturedOwnerOnce(t *testing.T) {
	ctx := context.Background()
	w, receipt := admitted(t)
	cmd := WithdrawIntentCommand{
		OperationID: "withdraw",
		Receipt:     receipt,
	}
	// Withdrawal does not ask for an active fence.
	w.active = false
	if err := w.service.WithdrawIntent(ctx, cmd); err != nil || w.logged("active") != 0 {
		t.Fatal(err, w.log)
	}
	w.order(t, "claim", "chat-withdraw")
	w.log = nil
	if err := w.service.WithdrawIntent(ctx, cmd); err != nil || len(w.log) != 0 {
		t.Fatal("repeated withdrawal reached a port", err, w.log)
	}
}

func TestWithdrawFailuresStayUnknown(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		change   func(*world, *WithdrawIntentCommand, context.CancelFunc)
		want     string
		poisoned bool
	}{
		"cancelled": {func(_ *world, _ *WithdrawIntentCommand, stop context.CancelFunc) { stop() }, "read_intent_invalid", false},
		"claim": {func(w *world, _ *WithdrawIntentCommand, _ context.CancelFunc) {
			w.fail["claim"] = errors.New("claim")
		}, "claim", false},
		"chat": {func(w *world, _ *WithdrawIntentCommand, _ context.CancelFunc) {
			w.fail["chat-withdraw"] = errors.New("x")
		}, "read_intent_withdrawal_unconfirmed", true},
		"refused": {func(w *world, _ *WithdrawIntentCommand, _ context.CancelFunc) {
			w.fail["chat-withdraw"] = domain.IntentRefusal("CHAT_LIFECYCLE_BUSY")
		}, "refused CHAT_LIFECYCLE_BUSY", false},
	} {
		w, receipt := admitted(t)
		call, stop := context.WithCancel(ctx)
		cmd := WithdrawIntentCommand{
			OperationID: "withdraw",
			Receipt:     receipt,
		}
		c.change(w, &cmd, stop)
		err := w.service.WithdrawIntent(call, cmd)
		stop()
		if outcome(err) != c.want || (w.poisoned != 0) != c.poisoned {
			t.Fatal(name, outcome(err), w.log)
		}
	}
}

// Nothing is begun by a refusal, so the same preview is withdrawn later.
func TestARefusedWithdrawalMayBeAskedAgain(t *testing.T) {
	w, receipt := admitted(t)
	w.fail["chat-withdraw"] = domain.IntentRefusal("CHAT_LIFECYCLE_BUSY")
	if err := w.service.WithdrawIntent(context.Background(), WithdrawIntentCommand{
		OperationID: "first",
		Receipt:     receipt,
	}); err == nil {
		t.Fatal("a refusal was answered as done")
	}
	delete(w.fail, "chat-withdraw")
	if err := w.service.WithdrawIntent(context.Background(), WithdrawIntentCommand{
		OperationID: "second",
		Receipt:     receipt,
	}); err != nil {
		t.Fatal(err)
	}
}

func TestACallerThatLeavesDoesNotMakeAWithdrawalUnknown(t *testing.T) {
	w, receipt := admitted(t)
	ctx, leave := context.WithCancel(context.Background())
	w.hooks["chat-withdraw"] = leave
	if err := w.service.WithdrawIntent(ctx, WithdrawIntentCommand{
		OperationID: "withdraw",
		Receipt:     receipt,
	}); err != nil || w.poisoned != 0 {
		t.Fatal(err, w.log)
	}
	// The next question about it is answered from the record.
	w.log = nil
	if err := w.service.WithdrawIntent(context.Background(), WithdrawIntentCommand{
		OperationID: "again",
		Receipt:     receipt,
	}); err != nil || len(w.log) != 0 {
		t.Fatal(err, w.log)
	}
}
