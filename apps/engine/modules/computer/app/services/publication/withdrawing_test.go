package publication

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestActivationNeverRevivesAnOldLease(t *testing.T) {
	g := newHarness(t).svc
	current := new(activationCurrent)
	first, err := g.withdraw()
	if err != nil {
		t.Fatal(err)
	}
	old := admission(t, g, first, current)
	inspect := func(*authority.Binding) error { return nil }
	if old.WithCurrent(context.Background(), inspect) == nil {
		t.Fatal("inactive route admitted")
	}
	if err := activate(g, first); err != nil {
		t.Fatal(err)
	}
	if err := old.WithCurrent(context.Background(), inspect); err != nil {
		t.Fatal(err)
	}
	second, err := g.withdraw()
	if err != nil {
		t.Fatal(err)
	}
	if activate(g, first) == nil {
		t.Fatal("stale activation")
	}
	if err := activate(g, second); err != nil {
		t.Fatal(err)
	}
	if old.WithCurrent(context.Background(), inspect) == nil || current.calls != 1 {
		t.Fatal("reactivation revived prior lease")
	}
	fresh := admission(t, g, second, current)
	if err := fresh.WithCurrent(context.Background(), inspect); err != nil {
		t.Fatal(err)
	}
}
