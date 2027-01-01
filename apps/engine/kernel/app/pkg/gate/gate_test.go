package gate

import (
	"testing"
	"testing/synctest"
)

func TestALockHasOneHolderAndCanBeTried(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var lock Gate = New()
		lock.Lock()
		held := false
		go func() {
			lock.Lock()
			held = true
		}()
		synctest.Wait()
		if held {
			t.Fatal("a second holder")
		}
		select {
		case lock.(Lock) <- struct{}{}:
			t.Fatal("a held lock was taken by a try")
		default:
		}
		lock.Unlock()
		synctest.Wait()
		if !held {
			t.Fatal("the next one still waits")
		}
	})
}
