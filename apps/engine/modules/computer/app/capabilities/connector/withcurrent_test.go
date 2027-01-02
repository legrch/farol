package connector_test

import (
	"context"
	"errors"
	"testing"

	connectorcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/connector"
)

// Without a live owner the gate runs nothing and nothing is published.
func TestALentOwnerNeedsAnOwner(t *testing.T) {
	ran, refused := false, errors.New("unavailable")
	lent := connectorcap.Lent{Unavailable: func() error { return refused }}
	if err := lent.WithPublication(context.Background(), func(bool) error { ran = true; return nil }); err == nil || ran {
		t.Fatal("a slot without an owner ran under its gate", err)
	}
	if err := lent.Published(context.Background()); err == nil {
		t.Fatal("a slot without an owner is published")
	}
}
