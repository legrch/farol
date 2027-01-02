package connector

import (
	"context"
	"testing"
)

func TestNewSkipsUnbuiltSlots(t *testing.T) {
	one := 1
	var cancelled, settled, closed int
	s := New(Deps[int]{Slots: []*int{nil, &one, nil},
		Cancel: func(slot *int) { cancelled += *slot },
		Settle: func(slot *int) error {
			settled += *slot
			return nil
		},
		CloseLog: func() { closed++ }})
	result, err := s.Shutdown(context.Background(), ShutdownCommand{})
	if err != nil || result == nil || cancelled != 1 || settled != 1 || closed != 1 {
		t.Fatal(result, err, cancelled, settled, closed)
	}
}
