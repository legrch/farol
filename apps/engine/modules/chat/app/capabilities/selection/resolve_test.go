package selection_test

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/selection"
	domainselection "github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
)

func TestCapabilityResolveUsesItsDigester(t *testing.T) {
	d := &digester{}
	got, err := selection.New(d).Resolve(policy(), domainselection.ModelRequest{}, profiles(), "fixture-account")
	if err != nil || got == nil || d.calls != 1 {
		t.Fatal("Resolve skipped its digester", got, err, d.calls)
	}
}
