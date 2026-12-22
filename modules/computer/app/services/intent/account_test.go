package intent_test

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/modules/computer/app/ports/peer"
	intentsvc "github.com/legrch/farol/modules/computer/app/services/intent"
	"github.com/legrch/farol/modules/computer/domain/intent"
)

var confirmation = intentsvc.Approval{ConfirmedPrincipalKey: "principal", State: "observed", Source: "source", PrincipalKey: "principal", ObservedAtMillis: "1", ExpiresAtMillis: "100"}

func approveCommand(r peer.IntentReceipt) intentsvc.ApproveCommand {
	return intentsvc.ApproveCommand{OperationID: "approve", Receipt: r, Approval: confirmation}
}

// approvedWorld is a committed preview with an approved account.
func approvedWorld(t *testing.T) (*world, peer.IntentReceipt, string) {
	t.Helper()
	w, receipt := admitted(t)
	out, err := w.service.Approve(context.Background(), approveCommand(receipt))
	if err != nil {
		t.Fatal(err)
	}
	w.log = nil
	return w, receipt, out.Approved.ApprovalID
}

func TestApproveGrantsOnceAndReplaysExactly(t *testing.T) {
	ctx := context.Background()
	w, receipt := admitted(t)
	out, err := w.service.Approve(ctx, approveCommand(receipt))
	if err != nil || out.Approved.PrincipalKey != "principal" || out.Approved.ApprovalID == "" {
		t.Fatal(out, err)
	}
	w.order(t, "active", "account-open", "id", "claim", "approve-0", "active")
	p, _ := intentsvc.FixtureOf(w.service).Captured(receipt)
	account := p.Account().(*accountFake)
	if account.approved != (peer.IntentObservation{State: "observed", Source: "source", PrincipalKey: "principal", ObservedAtMillis: 1, ExpiresAtMillis: 100}) || account.id != out.Approved.ApprovalID {
		t.Fatal(account.approved)
	}
	w.log = nil
	again, err := w.service.Approve(ctx, approveCommand(receipt))
	if err != nil || again.Approved != out.Approved || len(w.log) != 0 {
		t.Fatal("replay reached a port", again, err, w.log)
	}
	changed := approveCommand(receipt)
	changed.Approval.ExpiresAtMillis = "101"
	if _, err = w.service.Approve(ctx, changed); outcome(err) != "refused read_intent_account_conflict" || len(w.log) != 0 {
		t.Fatal(err, w.log)
	}
}

func TestApproveRefusalsAndUnknownOutcomes(t *testing.T) {
	ctx := context.Background()
	failure := errors.New("failure")
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	for name, c := range map[string]struct {
		change   func(*world, *intentsvc.ApproveCommand, *context.Context, context.CancelFunc)
		want     string
		claimed  bool
		poisoned bool
	}{
		"cancelled": {func(_ *world, _ *intentsvc.ApproveCommand, c *context.Context, _ context.CancelFunc) { *c = cancelled }, "refused read_intent_account_invalid", false, false},
		"invalid": {func(_ *world, c *intentsvc.ApproveCommand, _ *context.Context, _ context.CancelFunc) {
			c.Invalid = true
		}, "refused read_intent_account_invalid", false, false},
		"principal": {func(_ *world, c *intentsvc.ApproveCommand, _ *context.Context, _ context.CancelFunc) {
			c.Approval.ConfirmedPrincipalKey = "other"
		}, "refused read_intent_account_invalid", false, false},
		"authority": {func(w *world, _ *intentsvc.ApproveCommand, _ *context.Context, _ context.CancelFunc) {
			w.active = false
		}, "refused read_intent_authority_withdrawn", false, false},
		"open": {func(w *world, _ *intentsvc.ApproveCommand, _ *context.Context, _ context.CancelFunc) {
			w.fail["account-open"] = failure
		}, "failure", false, false},
		"id": {func(w *world, _ *intentsvc.ApproveCommand, _ *context.Context, _ context.CancelFunc) {
			w.fail["id"] = failure
		}, "failure", false, false},
		"claim": {func(w *world, _ *intentsvc.ApproveCommand, _ *context.Context, _ context.CancelFunc) {
			w.fail["claim"] = failure
		}, "failure", true, false},
		"policy": {func(w *world, _ *intentsvc.ApproveCommand, _ *context.Context, _ context.CancelFunc) {
			w.fail["approve-0"] = intent.Refusal("POLICY")
		}, "refused POLICY", true, false},
		"late cancel": {func(w *world, _ *intentsvc.ApproveCommand, _ *context.Context, stop context.CancelFunc) {
			w.hooks["approve-0"] = stop
		}, "read_intent_account_unconfirmed", true, true},
		"cancel at the last fence": {func(w *world, _ *intentsvc.ApproveCommand, _ *context.Context, stop context.CancelFunc) {
			w.hooks["approve-0"] = func() { w.hooks["active"] = stop }
		}, "read_intent_account_unconfirmed", true, true},
		"late withdrawal": {func(w *world, _ *intentsvc.ApproveCommand, _ *context.Context, _ context.CancelFunc) {
			w.hooks["approve-0"] = func() { w.active = false }
		}, "read_intent_account_unconfirmed", true, true},
	} {
		w, receipt := admitted(t)
		call, stop := context.WithCancel(ctx)
		cmd := approveCommand(receipt)
		c.change(w, &cmd, &call, stop)
		out, err := w.service.Approve(call, cmd)
		stop()
		if out != nil || outcome(err) != c.want || (w.logged("claim") != 0) != c.claimed || (w.poisoned != 0) != c.poisoned {
			t.Fatal(name, out, outcome(err), w.log)
		}
		if p, ok := intentsvc.FixtureOf(w.service).Lookup("admit"); !ok || p.Approved() != nil {
			t.Fatal(name, "receipt retained")
		}
	}
}

func TestRevokeIsOneShotAndSurvivesPromotion(t *testing.T) {
	ctx := context.Background()
	w, receipt, approval := approvedWorld(t)
	cmd := intentsvc.RevokeCommand{OperationID: "revoke", Receipt: receipt, ApprovalID: "copied"}
	if _, err := w.service.Revoke(ctx, cmd); outcome(err) != "refused read_intent_account_not_owned" || w.logged("claim") != 0 {
		t.Fatal(err)
	}
	cmd.ApprovalID = approval
	// Revocation asks neither the activation fence nor the provider.
	w.active = false
	if _, err := w.service.Revoke(ctx, cmd); err != nil || w.logged("claim") != 1 || w.logged("revoke-1") != 1 || w.logged("active") != 0 {
		t.Fatal(err, w.log)
	}
	w.log = nil
	if _, err := w.service.Revoke(ctx, cmd); err != nil || len(w.log) != 0 {
		t.Fatal("replay reached a port", err, w.log)
	}
	if _, err := w.service.Approve(ctx, approveCommand(receipt)); outcome(err) != "refused read_intent_account_retired" {
		t.Fatal(err)
	}
}

func TestRevokeRefusalsAndUnknownOutcomes(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		change   func(*world, *intentsvc.RevokeCommand, context.CancelFunc)
		want     string
		poisoned bool
	}{
		"invalid": {func(_ *world, c *intentsvc.RevokeCommand, _ context.CancelFunc) { c.Invalid = true }, "refused read_intent_account_invalid", false},
		"claim": {func(w *world, _ *intentsvc.RevokeCommand, _ context.CancelFunc) {
			w.fail["claim"] = errors.New("claim")
		}, "claim", false},
		"failed": {func(w *world, _ *intentsvc.RevokeCommand, _ context.CancelFunc) { w.fail["revoke-1"] = errors.New("x") }, "read_intent_account_revoke_unconfirmed", true},
		"cancel": {func(w *world, _ *intentsvc.RevokeCommand, stop context.CancelFunc) { w.hooks["revoke-1"] = stop }, "read_intent_account_revoke_unconfirmed", true},
	} {
		w, receipt, approval := approvedWorld(t)
		call, stop := context.WithCancel(ctx)
		cmd := intentsvc.RevokeCommand{OperationID: "revoke", Receipt: receipt, ApprovalID: approval}
		c.change(w, &cmd, stop)
		_, err := w.service.Revoke(call, cmd)
		stop()
		p, _ := intentsvc.FixtureOf(w.service).Lookup("admit")
		if outcome(err) != c.want || (w.poisoned != 0) != c.poisoned || p.Revoked() {
			t.Fatal(name, outcome(err), w.log)
		}
	}
}
