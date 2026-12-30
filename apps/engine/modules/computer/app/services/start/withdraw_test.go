package start

import (
	"context"
	"testing"
)

func TestWithdrawWithNothingUnderWayIsSettled(t *testing.T) {
	_, s := newWorld(t, "stopped")
	result, err := s.Withdraw(context.Background(), WithdrawCommand{})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-result.Settled:
	default:
		t.Fatal("nothing is under way")
	}
}
