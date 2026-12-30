package process

import (
	"context"
	"errors"
	"testing"

	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

func TestCancelMapsTheAcknowledgementOfTheOwnedHandleOnly(t *testing.T) {
	c, _, _, prepared, _ := retainedContract(t)
	var failure *Failure
	if out, err := c.Cancel(context.Background(), CancelRequest{Handle: "other"}); out != nil || !errors.As(err, &failure) || failure.Code != "PROCESS_HANDLE_MISMATCH" || failure.Outcome != "refused" || prepared.child.cancels != 0 {
		t.Fatal("foreign handle reached the child", out, err)
	}
	out, err := c.Cancel(context.Background(), CancelRequest{Handle: "child"})
	if err != nil || out.Status != CancelStatus(processdomain.CancelStatusRequested) || prepared.child.cancels != 1 {
		t.Fatal(out, err)
	}
	var absent *Contract
	if out, err := absent.Cancel(context.Background(), CancelRequest{Handle: "child"}); out != nil || !errors.As(err, &failure) || failure.Code != "PROCESS_UNAVAILABLE" {
		t.Fatal("missing service accepted", out, err)
	}
	if cancelled(nil) != nil {
		t.Fatal("absence became an acknowledgement")
	}
}
