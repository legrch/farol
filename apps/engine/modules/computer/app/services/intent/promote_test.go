package intent

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/intent"
)

func promoteCommand(r intent.Receipt) PromoteIntentCommand {
	return PromoteIntentCommand{
		OperationID: "promote",
		Receipt:     r,
		Promotion: intent.Promotion{
			Selection:  capture.Selection,
			Resolution: capture.Resolution,
			Required:   capture.Required,
			Prompt:     "prompt",
		},
	}
}

// promotedWorld is a resolved preview that was sent.
func promotedWorld(t *testing.T) (*world, intent.Receipt, intent.Handle) {
	t.Helper()
	w, receipt, _ := resolvedWorld(t)
	out, err := w.service.PromoteIntent(context.Background(), promoteCommand(receipt))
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
	out, err := w.service.PromoteIntent(ctx, promoteCommand(receipt))
	if err != nil || out.Handle.ID == "" || out.Handle.Binding.OperationID != "admit" || w.owner(t).promotion != promoteCommand(receipt).Promotion {
		t.Fatal(out, err)
	}
	w.order(t, "claim", "active", "id", "chat-promote", "retain", "active", "chat-confirm", "active", "chat-publish")
	w.log = nil
	// The exact replay is answered before every later refusal and claims nothing.
	w.active = false
	again, err := w.service.PromoteIntent(ctx, promoteCommand(receipt))
	if err != nil || again.Handle != out.Handle || len(w.log) != 0 {
		t.Fatal("replay reached a port", err, w.log)
	}
	changed := promoteCommand(receipt)
	changed.Promotion.Prompt = "other"
	if _, err = w.service.PromoteIntent(ctx, changed); outcome(err) != "read_intent_conflict" || len(w.log) != 0 {
		t.Fatal(err)
	}
	if err = w.service.WithdrawIntent(ctx, WithdrawIntentCommand{
		OperationID: "w",
		Receipt:     receipt,
	}); outcome(err) != "read_intent_already_promoted" {
		t.Fatal(err)
	}
}

func TestPromotionRequiresTheExactRegisteredTurn(t *testing.T) {
	for _, fault := range []string{"error", "id", "binding"} {
		w, receipt, _ := resolvedWorld(t)
		owner := w.owner(t)
		switch fault {
		case "error":
			w.fail["retain"] = errors.New("registration refused")
		case "id":
			owner.registered = &intent.Handle{
				ID:      "different",
				Binding: owner.binding,
			}
		case "binding":
			owner.binding.TurnGeneration++
		}
		out, err := w.service.PromoteIntent(context.Background(), promoteCommand(receipt))
		p := w.service.captured["admit"]
		if out != nil || outcome(err) != "read_intent_promotion_unconfirmed" || !w.unknown || p.promoted != nil || w.logged("chat-confirm") != 0 {
			t.Fatal(fault, out, err, w.log)
		}
	}
}

func TestPromoteRefusalsFollowTheirOrder(t *testing.T) {
	ctx := context.Background()
	failure := errors.New("failure")
	for name, c := range map[string]struct {
		change   func(*world, *PromoteIntentCommand, context.CancelFunc)
		want     string
		claimed  bool
		poisoned bool
	}{
		"cancelled": {func(_ *world, _ *PromoteIntentCommand, stop context.CancelFunc) { stop() }, "read_intent_invalid", false, false},
		"selection": {func(_ *world, c *PromoteIntentCommand, _ context.CancelFunc) {
			c.Promotion.Selection.Alias = "other"
		}, "refused read_intent_selection_not_owned", false, false},
		"resolution": {func(_ *world, c *PromoteIntentCommand, _ context.CancelFunc) {
			c.Promotion.Resolution.TranslationID = "other"
		}, "refused read_intent_selection_not_owned", false, false},
		"controls":  {func(_ *world, c *PromoteIntentCommand, _ context.CancelFunc) { c.Promotion.Required.Mode = true }, "refused read_intent_selection_not_owned", false, false},
		"claim":     {func(w *world, _ *PromoteIntentCommand, _ context.CancelFunc) { w.fail["claim"] = failure }, "failure", true, false},
		"authority": {func(w *world, _ *PromoteIntentCommand, _ context.CancelFunc) { w.active = false }, "read_intent_authority_withdrawn", true, false},
		"id":        {func(w *world, _ *PromoteIntentCommand, _ context.CancelFunc) { w.fail["id"] = failure }, "failure", true, false},
		"chat":      {func(w *world, _ *PromoteIntentCommand, _ context.CancelFunc) { w.fail["chat-promote"] = failure }, "read_intent_promotion_unconfirmed", true, true},
		"chat busy": {func(w *world, _ *PromoteIntentCommand, _ context.CancelFunc) {
			w.fail["chat-promote"] = domain.IntentRefusal("busy")
		}, "refused busy", true, false},
		"chat cancelled": {func(w *world, _ *PromoteIntentCommand, stop context.CancelFunc) { w.hooks["chat-promote"] = stop }, "read_intent_promotion_unconfirmed", true, true},
	} {
		w, receipt, _ := resolvedWorld(t)
		call, stop := context.WithCancel(ctx)
		cmd := promoteCommand(receipt)
		c.change(w, &cmd, stop)
		out, err := w.service.PromoteIntent(call, cmd)
		stop()
		if out != nil || outcome(err) != c.want || (w.logged("claim") != 0) != c.claimed || (w.poisoned != 0) != c.poisoned || w.logged("retain") != 0 {
			t.Fatal(name, out, outcome(err), w.log)
		}
	}
}

func TestPromoteNeedsALiveApprovalAndNoWithdrawal(t *testing.T) {
	ctx := context.Background()
	w, receipt := admitted(t)
	if _, err := w.service.PromoteIntent(ctx, promoteCommand(receipt)); outcome(err) != "refused read_intent_account_not_approved" {
		t.Fatal(err)
	}
	// Withdrawal refuses ahead of the approval.
	if err := w.service.WithdrawIntent(ctx, WithdrawIntentCommand{
		OperationID: "w",
		Receipt:     receipt,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.service.PromoteIntent(ctx, promoteCommand(receipt)); outcome(err) != "refused read_intent_withdrawn" {
		t.Fatal(err)
	}
}

// A Chat that stayed busy captured nothing, so the same preview can still be
// promoted by a new operation.
func TestPromoteRefusedByABusyChatCanBeRepeated(t *testing.T) {
	ctx := context.Background()
	w, receipt, _ := resolvedWorld(t)
	w.fail["chat-promote"] = domain.IntentRefusal("busy")
	if out, err := w.service.PromoteIntent(ctx, promoteCommand(receipt)); out != nil || outcome(err) != "refused busy" {
		t.Fatal(out, err)
	}
	delete(w.fail, "chat-promote")
	again := promoteCommand(receipt)
	again.OperationID = "another-promotion"
	out, err := w.service.PromoteIntent(ctx, again)
	if err != nil || out == nil || out.Handle.ID == "" || w.poisoned != 0 || w.logged("chat-publish") != 1 {
		t.Fatal(out, err, w.log)
	}
}

// Promotion is complete only when its handle may be shown. A caller that left or
// an authority withdrawn before the queueing leaves the turn staged: the exact
// promotion is kept and nothing replaces it. One lost while the queueing write
// waited answers Chat false, after the root is poisoned, so Chat cancels the turn.
func TestPromoteInterruptedBeforeTheHandleStaysUnconfirmed(t *testing.T) {
	type after struct {
		registered bool
		confirmed  bool
		cancelled  bool
	}
	for wait, cases := range map[string]map[string]after{
		"chat-promote": {"cancel": {false, false, false}, "deactivate": {true, false, false}},
		"retain":       {"cancel": {true, false, false}, "deactivate": {true, false, false}},
		"chat-confirm": {"cancel": {true, true, true}, "deactivate": {true, true, true}},
	} {
		for interrupt, want := range cases {
			w, receipt, _ := resolvedWorld(t)
			ctx, cancel := context.WithCancel(context.Background())
			owner := w.owner(t)
			w.hooks[wait] = func() {
				if interrupt == "cancel" {
					cancel()
				} else {
					w.active = false
				}
			}
			out, err := w.service.PromoteIntent(ctx, promoteCommand(receipt))
			cancel()
			p := w.service.captured["admit"]
			if out != nil || outcome(err) != "read_intent_promotion_unconfirmed" || !w.unknown || w.logged("retain") > 1 || (p.promoted != nil) != want.registered {
				t.Fatal(wait, interrupt, out, outcome(err), w.log)
			}
			if (w.logged("chat-confirm") == 1) != want.confirmed || (w.logged("chat-cancel") == 1) != want.cancelled || owner.refusedFirst != want.cancelled || w.logged("chat-publish") != 0 {
				t.Fatal(wait, interrupt, "queue steps", w.log, owner.refusedFirst)
			}
			w.log = nil
			if again, err := w.service.PromoteIntent(context.Background(), promoteCommand(receipt)); again != nil || outcome(err) != "read_intent_unavailable" || len(w.log) != 0 {
				t.Fatal(wait, interrupt, "replayed", again, err, w.log)
			}
		}
	}
}

// A lost queueing, publication or cancel keeps the one outcome and is never
// repeated.
func TestPromoteLostQueueingStaysUnconfirmed(t *testing.T) {
	failure := errors.New("failure")
	before := []string{"claim", "active", "id", "chat-promote", "retain", "active", "chat-confirm"}
	for name, c := range map[string]struct {
		change func(*world)
		want   []string
	}{
		"queueing lost":    {func(w *world) { w.fail["chat-confirm"] = failure }, []string{"poison"}},
		"publication lost": {func(w *world) { w.fail["chat-publish"] = failure }, []string{"active", "chat-publish", "poison"}},
		"cancel lost": {func(w *world) {
			w.hooks["chat-confirm"] = func() { w.active = false }
			w.fail["chat-cancel"] = failure
		}, []string{"active", "poison", "chat-cancel", "poison"}},
	} {
		w, receipt, _ := resolvedWorld(t)
		c.change(w)
		out, err := w.service.PromoteIntent(context.Background(), promoteCommand(receipt))
		if out != nil || outcome(err) != "read_intent_promotion_unconfirmed" || !w.unknown {
			t.Fatal(name, out, outcome(err))
		}
		w.order(t, slices.Concat(before, c.want)...)
	}
}

func TestPromoteChecksTheCallerAfterTheFence(t *testing.T) {
	// The fence check may wait: a caller that left meanwhile gets no handle,
	// before the queueing write and after it.
	for name, c := range map[string]struct {
		wait      string
		confirmed int
		cancelled int
	}{
		"before queueing": {"retain", 0, 0},
		"after queueing":  {"chat-confirm", 1, 1},
	} {
		w, receipt, _ := resolvedWorld(t)
		ctx, cancel := context.WithCancel(context.Background())
		w.hooks[c.wait] = func() { w.hooks["active"] = cancel }
		out, err := w.service.PromoteIntent(ctx, promoteCommand(receipt))
		cancel()
		if out != nil || outcome(err) != "read_intent_promotion_unconfirmed" || !w.unknown || w.logged("chat-confirm") != c.confirmed || w.logged("chat-cancel") != c.cancelled {
			t.Fatal(name, out, outcome(err), w.log)
		}
	}
}

func TestSendIsGuardedInItsOrder(t *testing.T) {
	ctx := context.Background()
	w, _, _ := promotedWorld(t)
	owner := w.owner(t)
	// A follow-up keeps the ceiling under its own current turn.
	send := sendFake{
		currentFunc: owner.turn("followup", "send"),
		w:           w,
	}
	w.hooks["send"] = func() {
		if w.effects.held || w.state.held {
			t.Error("a Send took a root gate")
		}
	}
	if err := owner.authorize(ctx, send); err != nil {
		t.Fatal(err)
	}
	// The issuer correlates once, then the snapshot is read under the guards:
	// Access, activation, account grant, exact Send.
	want := []string{"account-facts", "new-issuer", "issue", "activation", "grant", "send", "access", "activation", "grant", "send"}
	if !slices.Equal(w.log, want) {
		t.Fatal(w.log)
	}
}

func TestSendRefusals(t *testing.T) {
	ctx := context.Background()
	failure := errors.New("failure")
	for _, at := range []string{"account-facts", "new-issuer", "issue", "activation", "grant", "send", "access"} {
		w, _, _ := promotedWorld(t)
		owner := w.owner(t)
		w.fail[at] = failure
		if err := owner.authorize(ctx, sendFake{
			currentFunc: owner.turn("turn", "send"),
			w:           w,
		}); !errors.Is(err, failure) {
			t.Fatal(at, err)
		}
	}
	w, _, _ := promotedWorld(t)
	owner := w.owner(t)
	if err := owner.authorize(ctx, nil); outcome(err) != "read_intent_authority_unavailable" {
		t.Fatal(err)
	}
	for _, turn := range []string{"", "other-participant"} {
		send := sendFake{
			currentFunc: owner.turn(turn, "send"),
			w:           w,
		}
		if turn != "" {
			binding := owner.binding
			binding.ParticipantID = "other"
			other := ownerFake{
				w:       w,
				binding: binding,
			}
			send.currentFunc = other.turn("turn", "send")
		}
		if err := owner.authorize(ctx, send); outcome(err) != "read_intent_authority_crossed" {
			t.Fatal(turn, err)
		}
	}
	// A later authority withdrawal closes the fence of the original admission.
	w.active = false
	if err := owner.authorize(ctx, sendFake{
		currentFunc: owner.turn("turn", "send"),
		w:           w,
	}); err == nil || err.Error() != "crossed" {
		t.Fatal(err)
	}
}

func TestDisclosurePrecheckMatchesTheOriginalTurn(t *testing.T) {
	ctx := context.Background()
	w, _, _ := promotedWorld(t)
	owner := w.owner(t)
	if err := owner.before(ctx); err != nil {
		t.Fatal(err)
	}
	// It reads the route of the admission: activation and the original turn.
	want := []string{"issue", "activation", "chat-admission", "access", "activation", "chat-admission"}
	if !slices.Equal(w.log, want) {
		t.Fatal(w.log)
	}
	for _, at := range []string{"issue", "access"} {
		w.fail = map[string]error{at: errors.New("failure")}
		if err := owner.before(ctx); err == nil || err.Error() != "failure" {
			t.Fatal(at, err)
		}
	}
	w.fail = map[string]error{}
	owner.binding = intent.Binding{TurnID: "other"}
	if err := owner.before(ctx); outcome(err) != "read_intent_authority_crossed" {
		t.Fatal(err)
	}
}
