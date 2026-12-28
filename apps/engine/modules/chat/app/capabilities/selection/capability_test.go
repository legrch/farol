package selection_test

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	domainselection "github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
)

func TestCapabilityIsModelResolverOverItsDigester(t *testing.T) {
	var models client.ModelResolver = selection.New(&digester{})
	got, err := models.Resolve(policy(), domainselection.ModelRequest{}, profiles(), "fixture-account")
	if err != nil || got == nil {
		t.Fatal("port resolved nothing", got, err)
	}
	if got, err := models.Resolve(domainselection.TaskPolicy{}, domainselection.ModelRequest{}, profiles(), "fixture-account"); got != nil || !errors.Is(err, selection.ConfigInvalid) {
		t.Fatal("invalid policy resolved", got, err)
	}
}
