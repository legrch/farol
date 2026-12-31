package start

import "testing"

func TestWithdrawWithNothingUnderWayIsSettled(t *testing.T) {
	_, s := newWorld(t, "stopped")
	select {
	case <-s.withdraw():
	default:
		t.Fatal("nothing is under way")
	}
}
