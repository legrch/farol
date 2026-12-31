package drain

import (
	"context"
	"errors"
	"testing"
)

// An unknown end of the handoff is told to each asker.
func TestHandoffTellsItsEnd(t *testing.T) {
	unknown := errors.New("unknown")
	c := New(Dependencies{Handoff: Handoff{Retire: func(context.Context) error { return unknown }}})
	if err := c.Handoff(); err != unknown {
		t.Fatal(err)
	}
}
