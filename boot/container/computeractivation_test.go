package container

import (
	"sync"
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

// writeHeld reports a write hold.
func writeHeld(m *sync.RWMutex) bool {
	if m.TryRLock() {
		m.RUnlock()
		return false
	}
	return true
}
