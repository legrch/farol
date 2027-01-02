package selection

import (
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
)

func TestCapabilityResolveNamesTheSelectedRoute(t *testing.T) {
	got, err := New().Resolve(capabilityport.ResolveParams{
		Policy:    policy(),
		Requested: selection.ModelRequest{},
		Profiles:  profiles(),
		AccountID: "fixture-account",
	})
	if err != nil || got == nil || got.Resolution.TranslationID != "fixture-small-route" {
		t.Fatal("Resolve lost the selected route", got, err)
	}
}
