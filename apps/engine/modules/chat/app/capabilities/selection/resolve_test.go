package selection

import (
	"testing"

	domainselection "github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
)

func TestCapabilityResolveNamesTheSelectedRoute(t *testing.T) {
	got, err := New().Resolve(policy(), domainselection.ModelRequest{}, profiles(), "fixture-account")
	if err != nil || got == nil || got.Resolution.TranslationID != "fixture-small-route" {
		t.Fatal("Resolve lost the selected route", got, err)
	}
}
