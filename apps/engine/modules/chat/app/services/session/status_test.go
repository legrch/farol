package session

import (
	"context"
	"testing"
)

func TestStatusReportsTheInterruptedCommandWhenItIsAsked(t *testing.T) {
	interrupted := false
	s := New(Dependencies{Interrupted: func() bool { return interrupted }})
	for _, want := range []bool{false, true} {
		interrupted = want
		out, err := s.Status(context.Background(), StatusQuery{})
		if err != nil || out.Interrupted != want {
			t.Fatal(out, err)
		}
	}
}
