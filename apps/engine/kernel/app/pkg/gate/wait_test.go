package gate

import (
	"context"
	"testing"
	"testing/synctest"
)

func TestWaitWithAnEndedContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan struct{})
	if Wait(ctx, done) {
		t.Fatal("an open channel reported completion")
	}
	close(done)
	if !Wait(ctx, done) {
		t.Fatal("a closed channel lost to cancellation")
	}
}

func TestWaitReturnsTrueWhenTheChannelCloses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		done := make(chan struct{})
		result := make(chan bool, 1)
		go func() {
			result <- Wait(context.Background(), done)
		}()
		synctest.Wait()
		if len(result) != 0 {
			t.Fatal("the wait ended before the channel closed")
		}
		close(done)
		if !<-result {
			t.Fatal("closing the channel did not report completion")
		}
	})
}
