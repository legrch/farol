package clock

import (
	"testing"
	"time"
)

func TestAlarmRunsOnceAfterItsDelayAndAStoppedOneDoesNot(t *testing.T) {
	started := Client{}.Now()
	rang := make(chan time.Time, 2)
	Client{}.After(10*time.Millisecond, func() { rang <- Client{}.Now() })
	stopped := Client{}.After(time.Hour, func() { rang <- time.Time{} })
	if !stopped.Stop() || stopped.Stop() {
		t.Fatal("a waiting alarm was not stopped once")
	}
	select {
	case at := <-rang:
		if at.Sub(started) < 10*time.Millisecond {
			t.Fatal(at.Sub(started))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the alarm did not run")
	}
}
