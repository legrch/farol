package connector_test

import (
	"sync"
	"sync/atomic"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/services/connector"
)

func TestConcurrentPublicationHasOneOriginalAttempt(t *testing.T) {
	f := newFixture(t)
	start := make(chan struct{})
	var wg sync.WaitGroup
	var known atomic.Int64
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if err := connector.Borrow(f.owner).Publish(ctx); err == nil {
				known.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()
	if known.Load() != 1 || f.journal.publishes.Load() != 1 {
		t.Fatal("duplicate original", known.Load(), f.journal.publishes.Load())
	}
	if _, err := connector.Borrow(f.owner).Reconnect(ctx); err != nil {
		t.Fatal(err)
	}
}
