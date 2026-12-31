package workspace

import (
	"reflect"
	"testing"

	workspacedomain "github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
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
		if !reflect.DeepEqual(err, workspacedomain.Unavailable()) {
			t.Fatal(name, err)
		}
	}
}

func TestPeerKeepsTheRootIdentity(t *testing.T) {
	if got := Peer("p", "g"); got.ProfileId != "p" || got.BackendGeneration != "g" {
		t.Fatal(got)
	}
}
