package intent

import (
	"context"
	"errors"
	"testing"

	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/intent"
)

var capture = intent.Capture{
	Selection: intent.Selection{
		Provider:  "farol",
		AccountID: "principal",
	},
	Resolution: intent.Resolution{ConfigSHA256: "digest"},
	Required:   intent.Controls{Model: true},
}

type catalogueFake struct {
	w *world
}

func (c catalogueFake) Resolve(params peerport.ResolveParams) (*intent.Capture, error) {
	account := params.Account

	if err := c.w.at("resolve-" + account); err != nil {
		return nil, err
	}
	out := capture
	return &out, nil
}

func resolver(w *world) Resolver {
	return Previews{Service: w.service}.For(func() (peerport.IntentCatalogue, error) { return catalogueFake{w}, w.at("catalogue") },
		func(intent.Capture) bool { return w.at("valid") == nil })
}

func resolveCommand(r intent.Receipt) ResolveSelectionCommand {
	return ResolveSelectionCommand{
		OperationID: "resolve",
		Receipt:     r,
		Digest:      [32]byte{1},
	}
}

// resolvedWorld is an approved preview with a resolved selection.
func resolvedWorld(t *testing.T) (*world, intent.Receipt, string) {
	t.Helper()
	w, receipt, approval := approvedWorld(t)
	if _, err := resolver(w).ResolveSelection(context.Background(), resolveCommand(receipt)); err != nil {
		t.Fatal(err)
	}
	w.log = nil
	return w, receipt, approval
}

func TestResolveCapturesOnceForTheApprovedAccount(t *testing.T) {
	ctx := context.Background()
	w, receipt, _ := approvedWorld(t)
	out, err := resolver(w).ResolveSelection(ctx, resolveCommand(receipt))
	if err != nil || out.Capture != capture {
		t.Fatal(out, err)
	}
	w.order(t, "active", "catalogue", "resolve-principal", "claim", "valid", "active")
	w.log = nil
	again, err := resolver(w).ResolveSelection(ctx, resolveCommand(receipt))
	if err != nil || again.Capture != capture || len(w.log) != 0 {
		t.Fatal("replay reached a port", err, w.log)
	}
	changed := resolveCommand(receipt)
	changed.Digest = [32]byte{2}
	if _, err = resolver(w).ResolveSelection(ctx, changed); outcome(err) != "refused read_intent_selection_conflict" || len(w.log) != 0 {
		t.Fatal(err, w.log)
	}
}

func TestResolveRefusalsAndUnknownOutcomes(t *testing.T) {
	ctx := context.Background()
	failure := errors.New("CODE")
	for name, c := range map[string]struct {
		change   func(*world, *ResolveSelectionCommand, context.CancelFunc)
		want     string
		claimed  bool
		poisoned bool
	}{
		"cancelled": {func(_ *world, _ *ResolveSelectionCommand, stop context.CancelFunc) { stop() }, "refused read_intent_selection_invalid", false, false},
		"authority": {func(w *world, _ *ResolveSelectionCommand, _ context.CancelFunc) { w.active = false }, "refused read_intent_authority_withdrawn", false, false},
		"receipt":   {func(_ *world, c *ResolveSelectionCommand, _ context.CancelFunc) { c.Receipt.TaskID = "other" }, "read_intent_not_owned", false, false},
		"withdrawn": {func(w *world, _ *ResolveSelectionCommand, _ context.CancelFunc) {
			w.service.captured["admit"].withdrawn = true
		}, "refused read_intent_account_not_approved", false, false},
		"catalogue": {func(w *world, _ *ResolveSelectionCommand, _ context.CancelFunc) { w.fail["catalogue"] = failure }, "refused read_intent_selection_invalid", false, false},
		"resolver": {func(w *world, _ *ResolveSelectionCommand, _ context.CancelFunc) {
			w.fail["resolve-principal"] = failure
		}, "refused CODE", false, false},
		"expired": {func(w *world, _ *ResolveSelectionCommand, stop context.CancelFunc) {
			w.hooks["resolve-principal"] = stop
		}, "refused read_intent_selection_expired", false, false},
		"claim":       {func(w *world, _ *ResolveSelectionCommand, _ context.CancelFunc) { w.fail["claim"] = failure }, "CODE", true, false},
		"output":      {func(w *world, _ *ResolveSelectionCommand, _ context.CancelFunc) { w.fail["valid"] = failure }, "refused read_intent_selection_invalid", true, false},
		"late cancel": {func(w *world, _ *ResolveSelectionCommand, stop context.CancelFunc) { w.hooks["valid"] = stop }, "read_intent_selection_unconfirmed", true, true},
		"late withdrawal": {func(w *world, _ *ResolveSelectionCommand, _ context.CancelFunc) {
			w.hooks["valid"] = func() { w.active = false }
		}, "read_intent_selection_unconfirmed", true, true},
	} {
		w, receipt, _ := approvedWorld(t)
		call, stop := context.WithCancel(ctx)
		cmd := resolveCommand(receipt)
		c.change(w, &cmd, stop)
		out, err := resolver(w).ResolveSelection(call, cmd)
		stop()
		if out != nil || outcome(err) != c.want || (w.logged("claim") != 0) != c.claimed || (w.poisoned != 0) != c.poisoned {
			t.Fatal(name, out, outcome(err), w.log)
		}
		// Only a capture whose publication is unknown is retained.
		if p := w.service.captured["admit"]; (p.modelCapture != nil) != c.poisoned {
			t.Fatal(name, "capture retained")
		}
	}
}

func TestResolveNeedsALiveApproval(t *testing.T) {
	ctx := context.Background()
	w, receipt := admitted(t)
	if _, err := resolver(w).ResolveSelection(ctx, resolveCommand(receipt)); outcome(err) != "refused read_intent_account_not_approved" {
		t.Fatal(err)
	}
	// Withdrawal refuses ahead of the exact replay.
	w, receipt, _ = resolvedWorld(t)
	if err := w.service.WithdrawIntent(ctx, WithdrawIntentCommand{
		OperationID: "w",
		Receipt:     receipt,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := resolver(w).ResolveSelection(ctx, resolveCommand(receipt)); outcome(err) != "refused read_intent_account_not_approved" {
		t.Fatal(err)
	}
}
