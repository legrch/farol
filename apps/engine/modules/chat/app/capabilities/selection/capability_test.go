package selection

import (
	"errors"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
)

func TestCapabilityIsAModelResolver(t *testing.T) {
	var models capabilityport.ModelResolver = New()
	got, err := models.Resolve(capabilityport.ResolveParams{
		Policy:    policy(),
		Requested: selection.ModelRequest{},
		Profiles:  profiles(),
		AccountID: "fixture-account",
	})
	if err != nil || got == nil {
		t.Fatal("port resolved nothing", got, err)
	}
	if got, err := models.Resolve(capabilityport.ResolveParams{
		Policy:    selection.TaskPolicy{},
		Requested: selection.ModelRequest{},
		Profiles:  profiles(),
		AccountID: "fixture-account",
	}); got != nil || !errors.Is(err, configInvalid) {
		t.Fatal("invalid policy resolved", got, err)
	}
}
