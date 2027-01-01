package guide

import (
	"testing"
	"testing/synctest"
)

func TestGuideGateAdmitsOneCallerUntilUnlock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New(Deps{})
		s.mu.Lock()
		entered := make(chan struct{})
		go func() {
			s.mu.Lock()
			close(entered)
			s.mu.Unlock()
		}()
		synctest.Wait()
		select {
		case <-entered:
			t.Fatal("second caller entered while the gate was held")
		default:
		}
		s.mu.Unlock()
		<-entered
	})
}
