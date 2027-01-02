package desktop

import "testing"

func TestLoopRunsItsArgumentOnce(t *testing.T) {
	calls := 0
	if code := Loop(func() int { calls++; return 7 }); code != 7 || calls != 1 {
		t.Fatalf("code %d after %d calls", code, calls)
	}
}
