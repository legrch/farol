package clock

import (
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"

	"testing"
	"time"
)

func TestAlarmRunsOnceAfterItsDelayAndAStoppedOneDoesNot(t *testing.T) {
	started := Client{}.Now()
	rang := make(chan time.Time, 2)
	Client{}.After(clientport.AfterParams{
		Delay: 10 * time.Millisecond,
		Run:   func() { rang <- Client{}.Now() },
	})
	stopped := Client{}.After(clientport.AfterParams{
		Delay: time.Hour,
		Run:   func() { rang <- time.Time{} },
	})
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
