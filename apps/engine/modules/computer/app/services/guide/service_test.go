package guide

import (
	"testing"
	"testing/synctest"
)

func TestGuideGateAdmitsOneCallerUntilUnlock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New(Deps{})
		s.lock()
		entered := make(chan struct{})
		go func() {
			s.lock()
			close(entered)
			s.unlock()
		}()
		synctest.Wait()
		select {
		case <-entered:
			t.Fatal("second caller entered while the gate was held")
		default:
		}
		s.unlock()
		<-entered
	})
}
