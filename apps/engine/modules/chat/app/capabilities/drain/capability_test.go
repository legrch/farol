package drain

import (
	"context"
	"testing"
)

// A run that made no owner has no step for it: every ending passes over it.
func TestAnAbsentStepIsSkipped(t *testing.T) {
	c := New(Dependencies{Once: func(release func() error) error { return release() }, WithTimeout: context.WithTimeout})
	retired, err := c.Retire(context.Background())
	if retired != nil || err != nil {
		t.Fatal("retirement of nothing", retired, err)
	}
	if err := c.Session(context.Background()); err != nil {
		t.Fatal("session of nothing", err)
	}
	if err := c.Handoff(); err != nil {
		t.Fatal("the end of nothing", err)
	}
	if err := c.Close(); err != nil {
		t.Fatal("close of nothing", err)
	}
}
