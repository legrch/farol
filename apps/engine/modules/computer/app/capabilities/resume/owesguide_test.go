package resume

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestGuideLooksWithoutSpendingTheResumeOrOverridingTheOwner(t *testing.T) {
	w := compose(t, ready())
	g := w.service
	if g.OwesGuide() {
		t.Fatal("nothing was stopped")
	}
	w.changed()
	if !g.OwesGuide() || !g.OwesGuide() || w.givesBack() != "" || g.OwesGuide() {
		t.Fatal("expected exactly one resume")
	}
	w.changed()
	w.told(connector.StopSaved)
	w.changed()
	if g.OwesGuide() || w.givesBack() != domain.ErrConnectorDisconnected {
		t.Fatal("owner disconnected")
	}
}
