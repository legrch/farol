package intent_test

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/modules/computer/app/ports/peer"
	intentsvc "github.com/legrch/farol/modules/computer/app/services/intent"
)

var capture = peer.IntentCapture{Selection: peer.IntentSelection{Provider: "farol", AccountID: "principal"}, Resolution: peer.IntentResolution{ConfigSHA256: "digest"}, Required: peer.IntentControls{Model: true}}

type catalogueFake struct{ w *world }

func (c catalogueFake) Resolve(_ peer.IntentRequest, account string) (*peer.IntentCapture, error) {
	if err := c.w.at("resolve-" + account); err != nil {
		return nil, err
	}
	out := capture
	return &out, nil
}

func resolveCommand(w *world, r peer.IntentReceipt) intentsvc.ResolveCommand {
	return intentsvc.ResolveCommand{OperationID: "resolve", Receipt: r, Digest: [32]byte{1},
		Catalogue: func() (peer.IntentCatalogue, error) { return catalogueFake{w}, w.at("catalogue") },
		Valid:     func(peer.IntentCapture) bool { return w.at("valid") == nil }}
}

// resolvedWorld is an approved preview with a resolved selection.
func resolvedWorld(t *testing.T) (*world, peer.IntentReceipt, string) {
	t.Helper()
	w, receipt, approval := approvedWorld(t)
	if _, err := w.service.Resolve(context.Background(), resolveCommand(w, receipt)); err != nil {
		t.Fatal(err)
	}
	w.log = nil
	return w, receipt, approval
}

func TestResolveCapturesOnceForTheApprovedAccount(t *testing.T) {
	ctx := context.Background()
	w, receipt, _ := approvedWorld(t)
	out, err := w.service.Resolve(ctx, resolveCommand(w, receipt))
	if err != nil || out.Capture != capture {
		t.Fatal(out, err)
	}
	w.order(t, "active", "catalogue", "resolve-principal", "claim", "valid", "active")
	w.log = nil
	again, err := w.service.Resolve(ctx, resolveCommand(w, receipt))
	if err != nil || again.Capture != capture || len(w.log) != 0 {
		t.Fatal("replay reached a port", err, w.log)
	}
	changed := resolveCommand(w, receipt)
	changed.Digest = [32]byte{2}
	if _, err = w.service.Resolve(ctx, changed); outcome(err) != "refused read_intent_selection_conflict" || len(w.log) != 0 {
		t.Fatal(err, w.log)
	}
}

func TestResolveRefusalsAndUnknownOutcomes(t *testing.T) {
	ctx := context.Background()
	failure := errors.New("CODE")
	for name, c := range map[string]struct {
		change   func(*world, *intentsvc.ResolveCommand, context.CancelFunc)
		want     string
		claimed  bool
		poisoned bool
	}{
		"invalid":   {func(_ *world, c *intentsvc.ResolveCommand, _ context.CancelFunc) { c.Invalid = true }, "refused read_intent_selection_invalid", false, false},
		"authority": {func(w *world, _ *intentsvc.ResolveCommand, _ context.CancelFunc) { w.active = false }, "refused read_intent_authority_withdrawn", false, false},
		"catalogue": {func(w *world, _ *intentsvc.ResolveCommand, _ context.CancelFunc) { w.fail["catalogue"] = failure }, "refused read_intent_selection_invalid", false, false},
		"resolver": {func(w *world, _ *intentsvc.ResolveCommand, _ context.CancelFunc) {
			w.fail["resolve-principal"] = failure
		}, "refused CODE", false, false},
		"expired": {func(w *world, _ *intentsvc.ResolveCommand, stop context.CancelFunc) {
			w.hooks["resolve-principal"] = stop
		}, "refused read_intent_selection_expired", false, false},
		"claim":       {func(w *world, _ *intentsvc.ResolveCommand, _ context.CancelFunc) { w.fail["claim"] = failure }, "CODE", true, false},
		"output":      {func(w *world, _ *intentsvc.ResolveCommand, _ context.CancelFunc) { w.fail["valid"] = failure }, "refused read_intent_selection_invalid", true, false},
		"late cancel": {func(w *world, _ *intentsvc.ResolveCommand, stop context.CancelFunc) { w.hooks["valid"] = stop }, "read_intent_selection_unconfirmed", true, true},
		"late withdrawal": {func(w *world, _ *intentsvc.ResolveCommand, _ context.CancelFunc) {
			w.hooks["valid"] = func() { w.active = false }
		}, "read_intent_selection_unconfirmed", true, true},
	} {
		w, receipt, _ := approvedWorld(t)
		call, stop := context.WithCancel(ctx)
		cmd := resolveCommand(w, receipt)
		c.change(w, &cmd, stop)
		out, err := w.service.Resolve(call, cmd)
		stop()
		if out != nil || outcome(err) != c.want || (w.logged("claim") != 0) != c.claimed || (w.poisoned != 0) != c.poisoned {
			t.Fatal(name, out, outcome(err), w.log)
		}
	}
}

func TestResolveNeedsALiveApproval(t *testing.T) {
	ctx := context.Background()
	w, receipt := admitted(t)
	if _, err := w.service.Resolve(ctx, resolveCommand(w, receipt)); outcome(err) != "refused read_intent_account_not_approved" {
		t.Fatal(err)
	}
	w, receipt, approval := resolvedWorld(t)
	if _, err := w.service.Revoke(ctx, intentsvc.RevokeCommand{OperationID: "revoke", Receipt: receipt, ApprovalID: approval}); err != nil {
		t.Fatal(err)
	}
	// Retirement refuses ahead of the exact replay.
	if _, err := w.service.Resolve(ctx, resolveCommand(w, receipt)); outcome(err) != "refused read_intent_account_not_approved" {
		t.Fatal(err)
	}
}
