package intent

import (
	"context"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestWithdrawalMapsTheReceipt(t *testing.T) {
	f := newFixture()
	got, err := f.adapter.Withdraw(context.Background(), "withdraw", wire.ChatReadIntentWithdraw{Admission: response})
	if err != nil || got.Admission != response {
		t.Fatal(got, err)
	}
	if c := f.owner.withdraw; c.OperationID != "withdraw" || c.Invalid || c.Receipt != held {
		t.Fatalf("%+v", c)
	}
	_, _ = f.adapter.Withdraw(context.Background(), "", wire.ChatReadIntentWithdraw{Admission: response})
	if !f.owner.withdraw.Invalid {
		t.Fatal("invalid operation ID accepted")
	}
}
