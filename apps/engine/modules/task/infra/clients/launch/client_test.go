package launch

import "testing"

func TestLaunchedWakesTheReaderOncePerNotice(t *testing.T) {
	calls := 0
	reader := New(func() { calls++ })
	reader.Launched()
	reader.Launched()
	if calls != 2 {
		t.Fatal(calls)
	}
}
