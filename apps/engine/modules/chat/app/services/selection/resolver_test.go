package selection_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/selection"
	domainselection "github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
)

func TestResolverIsResolveOverItsDigester(t *testing.T) {
	var models client.ModelResolver = selection.Resolver{Digests: &digester{}}
	got, err := models.Resolve(policy(), domainselection.ModelRequest{}, profiles(), "fixture-account")
	want, directErr := selection.Resolve(&digester{}, policy(), domainselection.ModelRequest{}, profiles(), "fixture-account")
	if err != nil || directErr != nil || !reflect.DeepEqual(got, want) {
		t.Fatal("port capture differs from Resolve", got, want, err, directErr)
	}
	if got, err := models.Resolve(domainselection.TaskPolicy{}, domainselection.ModelRequest{}, profiles(), "fixture-account"); got != nil || !errors.Is(err, selection.ConfigInvalid) {
		t.Fatal("invalid policy resolved", got, err)
	}
}
