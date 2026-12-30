package parent

import (
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

type backend struct{ Backend }

func (backend) Peer() wire.Context { return wire.Context{ProfileId: "abc", BackendGeneration: "8"} }
func (backend) Owner() string      { return "desktop" }

func TestOriginNamesTheCurrentBackend(t *testing.T) {
	if got := Origin(backend{}); got.ProfileID != "abc" || got.BackendGeneration != "8" || got.OwnerID != "desktop" {
		t.Fatal(got)
	}
}
