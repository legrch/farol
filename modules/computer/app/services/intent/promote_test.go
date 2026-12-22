package intent_test

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/modules/computer/app/port"
	intentsvc "github.com/legrch/farol/modules/computer/app/services/intent"
)

func promoteCommand(r port.IntentReceipt) intentsvc.PromoteCommand {
	return intentsvc.PromoteCommand{OperationID: "promote", Receipt: r, Promotion: port.IntentPromotion{Selection: capture.Selection, Resolution: capture.Resolution, Required: capture.Required, Prompt: "prompt"}}
}

// promotedWorld is a resolved preview that was sent.
func promotedWorld(t *testing.T) (*world, port.IntentReceipt, port.IntentHandle) {
	t.Helper()
	w, receipt, _ := resolvedWorld(t)
	out, err := w.service.Promote(context.Background(), promoteCommand(receipt))
	if err != nil {
		t.Fatal(err)
	}
	w.log = nil
	return w, receipt, out.Handle
}

func TestPromoteRetainsOneTurnAfterChatReturned(t *testing.T) {
	ctx := context.Background()
	w, receipt, _ := resolvedWorld(t)
	w.hooks["chat-promote"] = func() {
		if !w.effects.held || w.state.held {
			t.Error("Chat promoted outside the effects gate, or under the state gate")
		}
	}
	w.hooks["retain"] = w.hooks["chat-promote"]
	out, err := w.service.Promote(ctx, promoteCommand(receipt))
	if err != nil || out.Handle.ID == "" || out.Handle.Binding.OperationID != "admit" || w.owner(t).promotion != promoteCommand(receipt).Promotion {
		t.Fatal(out, err)
	}
	w.order(t, "claim", "active", "id", "chat-promote", "retain")
	w.log = nil
	// The exact replay is answered before every later refusal and claims nothing.
	w.active = false
	again, err := w.service.Promote(ctx, promoteCommand(receipt))
	if err != nil || again.Handle != out.Handle || len(w.log) != 0 {
		t.Fatal("replay reached a port", err, w.log)
	}
	changed := promoteCommand(receipt)
	changed.Promotion.Prompt = "other"
	if _, err = w.service.Promote(ctx, changed); outcome(err) != "read_intent_conflict" || len(w.log) != 0 {
		t.Fatal(err)
	}
	if _, err = w.service.Withdraw(ctx, intentsvc.WithdrawCommand{OperationID: "w", Receipt: receipt}); outcome(err) != "read_intent_already_promoted" {
		t.Fatal(err)
	}
}

func TestPromoteRefusalsFollowTheirOrder(t *testing.T) {
	ctx := context.Background()
	failure := errors.New("failure")
	for name, c := range map[string]struct {
		change   func(*world, *intentsvc.PromoteCommand, context.CancelFunc)
		want     string
		claimed  bool
		poisoned bool
	}{
		"invalid":   {func(_ *world, c *intentsvc.PromoteCommand, _ context.CancelFunc) { c.Invalid = true }, "read_intent_invalid", false, false},
		"cancelled": {func(_ *world, _ *intentsvc.PromoteCommand, stop context.CancelFunc) { stop() }, "read_intent_invalid", false, false},
		"selection": {func(_ *world, c *intentsvc.PromoteCommand, _ context.CancelFunc) {
			c.Promotion.Selection.Alias = "other"
		}, "refused read_intent_selection_not_owned", false, false},
		"resolution": {func(_ *world, c *intentsvc.PromoteCommand, _ context.CancelFunc) {
			c.Promotion.Resolution.TranslationID = "other"
		}, "refused read_intent_selection_not_owned", false, false},
		"controls":       {func(_ *world, c *intentsvc.PromoteCommand, _ context.CancelFunc) { c.Promotion.Required.Mode = true }, "refused read_intent_selection_not_owned", false, false},
		"claim":          {func(w *world, _ *intentsvc.PromoteCommand, _ context.CancelFunc) { w.fail["claim"] = failure }, "failure", true, false},
		"authority":      {func(w *world, _ *intentsvc.PromoteCommand, _ context.CancelFunc) { w.active = false }, "read_intent_authority_withdrawn", true, false},
		"id":             {func(w *world, _ *intentsvc.PromoteCommand, _ context.CancelFunc) { w.fail["id"] = failure }, "failure", true, false},
		"chat":           {func(w *world, _ *intentsvc.PromoteCommand, _ context.CancelFunc) { w.fail["chat-promote"] = failure }, "read_intent_promotion_unconfirmed", true, true},
		"chat cancelled": {func(w *world, _ *intentsvc.PromoteCommand, stop context.CancelFunc) { w.hooks["chat-promote"] = stop }, "read_intent_promotion_unconfirmed", true, true},
	} {
		w, receipt, _ := resolvedWorld(t)
		call, stop := context.WithCancel(ctx)
		cmd := promoteCommand(receipt)
		c.change(w, &cmd, stop)
		out, err := w.service.Promote(call, cmd)
		stop()
		if out != nil || outcome(err) != c.want || (w.logged("claim") != 0) != c.claimed || (w.poisoned != 0) != c.poisoned || w.logged("retain") != 0 {
			t.Fatal(name, out, outcome(err), w.log)
		}
	}
}

func TestPromoteNeedsALiveApprovalAndNoWithdrawal(t *testing.T) {
	ctx := context.Background()
	w, receipt, approval := resolvedWorld(t)
	if _, err := w.service.Revoke(ctx, intentsvc.RevokeCommand{OperationID: "revoke", Receipt: receipt, ApprovalID: approval}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.service.Promote(ctx, promoteCommand(receipt)); outcome(err) != "refused read_intent_account_not_approved" {
		t.Fatal(err)
	}
	// Withdrawal refuses ahead of the approval.
	if _, err := w.service.Withdraw(ctx, intentsvc.WithdrawCommand{OperationID: "w", Receipt: receipt}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.service.Promote(ctx, promoteCommand(receipt)); outcome(err) != "refused read_intent_withdrawn" {
		t.Fatal(err)
	}
}

// Promotion is complete only when its handle may be shown. A caller that left or
// an authority withdrawn while Chat committed, or while the turn was registered,
// leaves it unconfirmed: the exact promotion is kept and nothing replaces it.
func TestPromoteInterruptedBeforeTheHandleStaysUnconfirmed(t *testing.T) {
	for wait, retained := range map[string]map[string]bool{
		// A caller that left during the commit never reaches the registry.
		"chat-promote": {"cancel": false, "deactivate": true},
		"retain":       {"cancel": true, "deactivate": true},
	} {
		for interrupt, registered := range retained {
			w, receipt, _ := resolvedWorld(t)
			ctx, cancel := context.WithCancel(context.Background())
			w.hooks[wait] = func() {
				if interrupt == "cancel" {
					cancel()
				} else {
					w.active = false
				}
			}
			out, err := w.service.Promote(ctx, promoteCommand(receipt))
			cancel()
			p, _ := intentsvc.FixtureOf(w.service).Lookup("admit")
			if out != nil || outcome(err) != "read_intent_promotion_unconfirmed" || w.poisoned != 1 || w.logged("retain") > 1 || (p.Promoted() != nil) != registered {
				t.Fatal(wait, interrupt, out, outcome(err), w.log)
			}
			w.log = nil
			if again, err := w.service.Promote(context.Background(), promoteCommand(receipt)); again != nil || outcome(err) != "read_intent_unavailable" || len(w.log) != 0 {
				t.Fatal(wait, interrupt, "replayed", again, err, w.log)
			}
		}
	}
}

func TestPromoteChecksTheCallerAfterTheFence(t *testing.T) {
	w, receipt, _ := resolvedWorld(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// The last fence check may wait: a caller that left meanwhile gets no handle.
	w.hooks["retain"] = func() { w.hooks["active"] = cancel }
	out, err := w.service.Promote(ctx, promoteCommand(receipt))
	if out != nil || outcome(err) != "read_intent_promotion_unconfirmed" || w.poisoned != 1 {
		t.Fatal(out, outcome(err), w.log)
	}
}
