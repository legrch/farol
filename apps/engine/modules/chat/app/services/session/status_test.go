package session

import (
	"context"
	"testing"
)

type history bool

func (h *history) Interrupted() bool {
	return bool(*h)
}

func TestStatusReportsTheInterruptedCommandWhenItIsAsked(t *testing.T) {
	var interrupted history
	s := New(Deps{History: &interrupted})
	for _, want := range []bool{false, true} {
		interrupted = history(want)
		out, err := s.ReadSessionStatus(context.Background())
		if err != nil || out.Interrupted != want {
			t.Fatal(out, err)
		}
	}
}
