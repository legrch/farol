package drain

import (
	"context"
	"errors"
	"testing"
)

// An unknown end of the handoff ends a retirement before the next owner.
func TestRetireStopsAtAnUnknownEndOfTheHandoff(t *testing.T) {
	unknown := errors.New("unknown")
	c := New(Dependencies{
		Handoff:     Handoff{Retire: func(context.Context) error { return unknown }},
		Publication: Publication{Freeze: func(context.Context) error { t.Error("a later owner was frozen"); return nil }},
	})
	if retired, err := c.Retire(context.Background()); retired != nil || err != unknown {
		t.Fatal(retired, err)
	}
}
