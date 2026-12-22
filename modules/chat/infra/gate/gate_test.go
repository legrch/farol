package gate

import (
	"testing"
	"time"
)

func TestGateSerializesOneOwnerWithoutSharingState(t *testing.T) {
	first, second := New(), New()
	first.Lock()
	// An independent gate must not wait for the first owner.
	second.Lock()
	second.Unlock()
	entered := make(chan struct{})
	go func() {
		first.Lock()
		defer first.Unlock()
		close(entered)
	}()
	select {
	case <-entered:
		t.Fatal("a second caller entered a held gate")
	case <-time.After(50 * time.Millisecond):
	}
	first.Unlock()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("unlocked gate never admitted the waiter")
	}
}
