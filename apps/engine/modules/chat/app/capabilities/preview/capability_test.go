package preview

import (
	"sync"
	"testing"
)

func TestANewSlotHoldsNoPreview(t *testing.T) {
	if got, err := New(new(sync.Mutex)).Take(); got != nil || err != nil {
		t.Fatal(got, err)
	}
}
