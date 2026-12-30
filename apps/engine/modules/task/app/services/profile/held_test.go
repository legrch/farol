package profile

import (
	"testing"
)

func TestHeldReadsOnlyAPresentHolder(t *testing.T) {
	type holder struct{ value *int }
	value := 1
	read := func(h *holder) *int { return h.value }
	if Held(&holder{&value}, read) != &value || Held(nil, read) != nil {
		t.Fatal("holder was not read, or an absent one was")
	}
}
