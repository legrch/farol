package update

import (
	"context"
	"testing"

	rules "github.com/legrch/farol/modules/release/domain/update"
)

func (f *fixture) quit(receipt *rules.Receipt, deadline int64) *pending {
	f.t.Helper()
	return f.call(func(ctx context.Context) error {
		result, err := f.service.ApplyOnQuit(ctx, ApplyOnQuitCommand{
			Request: rules.QuitRequest{Kind: rules.OrdinaryQuit, DeadlineAt: deadline}, Eligibility: rules.Eligible,
		})
		if err == nil {
			*receipt = result.Receipt
		}
		return err
	})
}

func TestApplyOnQuitReturnsTheReceiptToEveryCaller(t *testing.T) {
	f := setup(t, rules.Ports{ReadOnQuit: true, ApplyOnQuit: true})
	f.retained()
	var first, second rules.Receipt
	a, b := f.quit(&first, 9_000), f.quit(&second, 99_000)
	effect := f.reply(rules.ApplyQuitting, rules.Handoff{Status: rules.Accepted})
	if effect.DeadlineAt != 9_000 || effect.Package != staged {
		t.Fatalf("applied %+v", effect)
	}
	a.succeeds()
	b.succeeds()
	if want := (rules.Receipt{Status: rules.ReceiptAccepted}); first != want || second != want {
		t.Fatalf("receipts %+v %+v", first, second)
	}
	if got := f.status().Quit; got.Status != rules.QuitSettled || got.DeadlineAt != 9_000 {
		t.Fatalf("quit %+v", got)
	}
}
