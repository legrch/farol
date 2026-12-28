package root

import (
	"reflect"
	"testing"

	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestComposableNeedsIdentityAndParts(t *testing.T) {
	backend := wire.Context{ProfileId: "profile", BackendGeneration: "backend"}
	if err := Composable(backend, "owner", "computer", true, true); err != nil {
		t.Fatal(err)
	}
	for name, err := range map[string]error{
		"part":     Composable(backend, "owner", "computer", true, false),
		"owner":    Composable(backend, "", "computer"),
		"computer": Composable(backend, "owner", ""),
		"peer":     Composable(wire.Context{ProfileId: "profile"}, "owner", "computer"),
	} {
		if !reflect.DeepEqual(err, workspacect.StoreUnavailable()) {
			t.Fatal(name, err)
		}
	}
}
