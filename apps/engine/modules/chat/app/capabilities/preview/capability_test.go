package preview

import (
	"sync"
	"testing"
)

func TestANewSlotHoldsNoPreview(t *testing.T) {
	if got, err := New(new(sync.Mutex)).FindAndHold(); got != nil || err != nil {
		t.Fatal(got, err)
	}
}
