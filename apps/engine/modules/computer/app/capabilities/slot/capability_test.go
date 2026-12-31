package slot

import (
	"sync"
	"testing"
)

func TestNewIsFree(t *testing.T) {
	slot := New(&sync.Mutex{})
	if slot.Busy() || slot.Claimed() {
		t.Fatal("a new slot is held")
	}
}
