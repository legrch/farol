package selection

import (
	"errors"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
)

func TestCapabilityIsAModelResolver(t *testing.T) {
	var models capabilityport.ModelResolver = New()
	got, err := models.Resolve(policy(), selection.ModelRequest{}, profiles(), "fixture-account")
	if err != nil || got == nil {
		t.Fatal("port resolved nothing", got, err)
	}
	if got, err := models.Resolve(selection.TaskPolicy{}, selection.ModelRequest{}, profiles(), "fixture-account"); got != nil || !errors.Is(err, configInvalid) {
		t.Fatal("invalid policy resolved", got, err)
	}
}
