package selection_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/modules/chat/app/port"
	"github.com/legrch/farol/modules/chat/app/services/selection"
)

func TestResolverIsResolveOverItsDigester(t *testing.T) {
	var models port.ModelResolver = selection.Resolver{Digests: &digester{}}
	got, err := models.Resolve(policy(), port.ModelRequest{}, profiles(), "fixture-account")
	want, directErr := selection.Resolve(&digester{}, policy(), port.ModelRequest{}, profiles(), "fixture-account")
	if err != nil || directErr != nil || !reflect.DeepEqual(got, want) {
		t.Fatal("port capture differs from Resolve", got, want, err, directErr)
	}
	if got, err := models.Resolve(port.ModelPolicy{}, port.ModelRequest{}, profiles(), "fixture-account"); got != nil || !errors.Is(err, selection.ConfigInvalid) {
		t.Fatal("invalid policy resolved", got, err)
	}
}
