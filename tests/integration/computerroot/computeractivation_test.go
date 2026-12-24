package computerroot_test

import (
	"sync"
	"testing"
	"time"
)

// Lock witnesses for the P10b pins. A probe that wins a lock releases it at
// once; it never holds a lock the code under test waits for.
func mutexHeld(m *sync.Mutex) bool {
	if m.TryLock() {
		m.Unlock()
		return false
	}
	return true
}

// readHeld reports a read hold without a write hold.
func readHeld(m *sync.RWMutex) bool {
	if m.TryLock() {
		m.Unlock()
		return false
	}
	if m.TryRLock() {
		m.RUnlock()
		return true
	}
	return false
}

// writeHeld reports a write hold.
func writeHeld(m *sync.RWMutex) bool {
	if m.TryRLock() {
		m.RUnlock()
		return false
	}
	return true
}

// heldEventually waits until held reports true. It is the positive half of
// a lock-order witness: the code under test took a lock while the test holds
// one it orders after.
func heldEventually(t *testing.T, what string, held func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !held() {
		if time.Now().After(deadline) {
			t.Fatal(what, "was never held")
		}
		time.Sleep(time.Millisecond)
	}
}
