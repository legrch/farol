package relay

import (
	"context"
	"errors"
	"strings"
	"testing"

	relaysvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/relay"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestReturnPassesTheExactReceipt(t *testing.T) {
	in := wire.ChatComputerReceipt{ReceiptId: "receipt", HandleId: "handle", CallId: "call", RelayBinding: strings.Repeat("a", 64), RequestSHA256: strings.Repeat("b", 64), OutputSHA256: strings.Repeat("c", 64), OutputBytes: "4"}
	var failure error
	o := &owner{acknowledge: func(c relaysvc.AcknowledgeCommand) error {
		if c.Receipt != receipt(in) {
			t.Error(c.Receipt)
		}
		return failure
	}}
	a := New(o, host)
	method := a.Methods()["chat.computer.return"]
	if out, err := method.Handle(context.Background(), request("operation", in)); err != nil || out.Status != "ok" || o.calls != 1 {
		t.Fatal(out, err)
	}
	failure = errors.New("lost")
	if err := a.Return(context.Background(), in); err != failure {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	bad := in
	bad.OutputSHA256 = "bad"
	for _, err := range []error{a.Return(cancelled, in), a.Return(context.Background(), bad), a.Return(nil, in), New(nil, host).Return(context.Background(), in), (*Adapter)(nil).Return(context.Background(), in)} {
		if err == nil || !strings.HasPrefix(err.Error(), "COMPUTER_AUTHORITY_STORE_UNAVAILABLE") {
			t.Fatal(err)
		}
	}
	if o.calls != 2 {
		t.Fatal("refused receipt reached the owner", o.calls)
	}
}
