package connector

import (
	"context"
	"testing"
)

func TestNewSkipsUnbuiltSlots(t *testing.T) {
	one := 1
	var cancelled, settled, closed int
	s := New(Deps[int]{Slots: []*int{nil, &one, nil},
		Lifetimes: slotStub[int]{
			cancel: func(slot *int) { cancelled += *slot },
			settle: func(slot *int) error {
				settled += *slot
				return nil
			},
		},
		Log: logStub(func() { closed++ })})
	err := s.Shutdown(context.Background(), ShutdownCommand{})
	if err != nil || cancelled != 1 || settled != 1 || closed != 1 {
		t.Fatal(err, cancelled, settled, closed)
	}
}

type slotStub[T any] struct {
	cancel func(*T)
	settle func(*T) error
}

func (s slotStub[T]) Cancel(slot *T) {
	s.cancel(slot)
}
func (s slotStub[T]) Settle(slot *T) error {
	return s.settle(slot)
}

type logStub func()

func (l logStub) Close() {
	l()
}
