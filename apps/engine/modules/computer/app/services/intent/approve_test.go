package intent

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/intent"
)

var confirmation = Confirmation{
	ConfirmedPrincipalKey: "principal",
	State:                 "observed",
	Source:                "source",
	PrincipalKey:          "principal",
	ObservedAtMillis:      "1",
	ExpiresAtMillis:       "100",
}

func approveCommand(r intent.Receipt) ApproveIntentCommand {
	return ApproveIntentCommand{
		OperationID:  "approve",
		Receipt:      r,
		Confirmation: confirmation,
	}
}

// approvedWorld is a committed preview with an approved account.
func approvedWorld(t *testing.T) (*world, intent.Receipt, string) {
	t.Helper()
	w, receipt := admitted(t)
	out, err := w.service.ApproveIntent(context.Background(), approveCommand(receipt))
	if err != nil {
		t.Fatal(err)
	}
	w.log = nil
	return w, receipt, out.Approved.ApprovalID
}

func TestApproveGrantsOnceAndReplaysExactly(t *testing.T) {
	ctx := context.Background()
	w, receipt := admitted(t)
	out, err := w.service.ApproveIntent(ctx, approveCommand(receipt))
	if err != nil || out.Approved.PrincipalKey != "principal" || out.Approved.ApprovalID == "" {
		t.Fatal(out, err)
	}
	w.order(t, "active", "account-open", "id", "claim", "approve-0", "active")
	p, _ := w.service.lookup(receipt)
	account := p.account.(*accountFake)
	if account.approved != (peerport.IntentObservation{
		State:            "observed",
		Source:           "source",
		PrincipalKey:     "principal",
		ObservedAtMillis: 1,
		ExpiresAtMillis:  100,
	}) || account.id != out.Approved.ApprovalID {
		t.Fatal(account.approved)
	}
	w.log = nil
	again, err := w.service.ApproveIntent(ctx, approveCommand(receipt))
	if err != nil || again.Approved != out.Approved || len(w.log) != 0 {
		t.Fatal("replay reached a port", again, err, w.log)
	}
	changed := approveCommand(receipt)
	changed.Confirmation.ExpiresAtMillis = "101"
	if _, err = w.service.ApproveIntent(ctx, changed); outcome(err) != "refused read_intent_account_conflict" || len(w.log) != 0 {
		t.Fatal(err, w.log)
	}
}

func TestApproveRefusalsAndUnknownOutcomes(t *testing.T) {
	ctx := context.Background()
	failure := errors.New("failure")
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	for name, c := range map[string]struct {
		change   func(*world, *ApproveIntentCommand, *context.Context, context.CancelFunc)
		want     string
		claimed  bool
		poisoned bool
	}{
		"cancelled": {func(_ *world, _ *ApproveIntentCommand, c *context.Context, _ context.CancelFunc) { *c = cancelled }, "refused read_intent_account_invalid", false, false},
		"principal": {func(_ *world, c *ApproveIntentCommand, _ *context.Context, _ context.CancelFunc) {
			c.Confirmation.ConfirmedPrincipalKey = "other"
		}, "refused read_intent_account_invalid", false, false},
		"authority": {func(w *world, _ *ApproveIntentCommand, _ *context.Context, _ context.CancelFunc) {
			w.active = false
		}, "refused read_intent_authority_withdrawn", false, false},
		"receipt": {func(_ *world, c *ApproveIntentCommand, _ *context.Context, _ context.CancelFunc) {
			c.Receipt.TaskID = "other"
		}, "read_intent_not_owned", false, false},
		"withdrawn": {func(w *world, c *ApproveIntentCommand, _ *context.Context, _ context.CancelFunc) {
			w.service.captured["admit"].withdrawn = true
		}, "refused read_intent_account_retired", false, false},
		"open": {func(w *world, _ *ApproveIntentCommand, _ *context.Context, _ context.CancelFunc) {
			w.fail["account-open"] = failure
		}, "failure", false, false},
		"id": {func(w *world, _ *ApproveIntentCommand, _ *context.Context, _ context.CancelFunc) {
			w.fail["id"] = failure
		}, "failure", false, false},
		"claim": {func(w *world, _ *ApproveIntentCommand, _ *context.Context, _ context.CancelFunc) {
			w.fail["claim"] = failure
		}, "failure", true, false},
		"policy": {func(w *world, _ *ApproveIntentCommand, _ *context.Context, _ context.CancelFunc) {
			w.fail["approve-0"] = domain.IntentRefusal("POLICY")
		}, "refused POLICY", true, false},
		"late cancel": {func(w *world, _ *ApproveIntentCommand, _ *context.Context, stop context.CancelFunc) {
			w.hooks["approve-0"] = stop
		}, "read_intent_account_unconfirmed", true, true},
		"cancel at the last fence": {func(w *world, _ *ApproveIntentCommand, _ *context.Context, stop context.CancelFunc) {
			w.hooks["approve-0"] = func() { w.hooks["active"] = stop }
		}, "read_intent_account_unconfirmed", true, true},
		"late withdrawal": {func(w *world, _ *ApproveIntentCommand, _ *context.Context, _ context.CancelFunc) {
			w.hooks["approve-0"] = func() { w.active = false }
		}, "read_intent_account_unconfirmed", true, true},
	} {
		w, receipt := admitted(t)
		call, stop := context.WithCancel(ctx)
		cmd := approveCommand(receipt)
		c.change(w, &cmd, &call, stop)
		out, err := w.service.ApproveIntent(call, cmd)
		stop()
		if out != nil || outcome(err) != c.want || (w.logged("claim") != 0) != c.claimed || (w.poisoned != 0) != c.poisoned {
			t.Fatal(name, out, outcome(err), w.log)
		}
		// Only a grant whose outcome is unknown keeps the account, never a receipt.
		if p, ok := w.service.captured["admit"]; !ok || p.accountReceipt != nil || (p.account != nil) != c.poisoned {
			t.Fatal(name, "grant retained")
		}
	}
}
