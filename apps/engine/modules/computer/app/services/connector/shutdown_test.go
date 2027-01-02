package connector

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func TestShutdownEndsBothLifetimesBeforeSettlingEither(t *testing.T) {
	first, second := errors.New("first"), errors.New("second")
	for _, last := range []error{nil, second} {
		var calls []string
		left, right := "left", "right"
		s := New(Deps[string]{Slots: []*string{&left, &right},
			Lifetimes: slotStub[string]{
				cancel: func(slot *string) { calls = append(calls, "cancel "+*slot) },
				settle: func(slot *string) error {
					calls = append(calls, "settle "+*slot)
					if slot == &left {
						return first
					}
					return last
				},
			},
			Log: logStub(func() { calls = append(calls, "log") })})
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		err := s.Shutdown(ctx, ShutdownCommand{})
		if !errors.Is(err, first) || errors.Is(err, second) != (last != nil) {
			t.Fatal(err)
		}
		if !slices.Equal(calls, []string{"cancel left", "cancel right", "settle left", "settle right", "log"}) {
			t.Fatal(calls)
		}
	}
}
