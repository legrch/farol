//go:build darwin || linux

package computerroot_test

import (
	"context"
	"maps"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/boot/container"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/tests/support/role"
)

// The socket that DialConnector starts serves the published methods and no more,
// and none of them without what it requires.
func TestNativeTheSocketAdmitsExactlyThePublishedMethods(t *testing.T) {
	role.Native(t)
	want := publishedMethods()
	dial, err := container.DialConnector(nil)
	if err != nil {
		t.Fatal(err)
	}
	// serves starts a real endpoint over exactly these methods and reports
	// whether its socket admits them.
	serves := func(names ...string) bool {
		methods := map[string]envelope.Method{}
		for _, name := range names {
			methods[name] = envelope.Method{Handle: func(context.Context, envelope.Request) (*envelope.Outcome, error) { return nil, nil }}
		}
		binding := wire.ComputerConnectorBinding{
			BuildId:             BuildID,
			ProfileId:           "profile",
			BackendGeneration:   "backend",
			RuntimeId:           "published",
			ConnectorGeneration: "1",
		}
		endpoint, err := dial(t.Context(), binding, methods)
		if err != nil {
			return false
		}
		if err := endpoint.Close(context.Background()); err != nil {
			t.Fatal(err)
		}
		endpoint.Retire()
		return true
	}
	all := slices.Collect(maps.Keys(want))
	if !serves(all...) {
		t.Fatal("the socket refuses the published methods")
	}
	for _, name := range wire.MethodNames() {
		required, published := want[name]
		beside := append([]string{name}, required...)
		slices.Sort(beside)
		beside = slices.Compact(beside)
		if serves(beside...) != published {
			t.Error("served beside what it requires", name, !published)
		}
		if published && serves(name) != (required == nil) {
			t.Error("served alone", name, required != nil)
		}
		for _, other := range required {
			if other != name && serves(slices.DeleteFunc(slices.Clone(beside), func(n string) bool { return n == other })...) {
				t.Error("served without", name, other)
			}
		}
	}
}
