package tunnel

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

func TestAHostFitsUntilAnotherIsOwnedOrTheOwnerIsShut(t *testing.T) {
	s := serve(t)
	other := tunnel.Host{Root: "/other"}
	if s.Fits(other) != "" || s.builds != 0 {
		t.Fatal("refused before an owner")
	}
	s.owned()
	if s.Fits(at) != "" || s.Fits(other) != tunnel.CodeUnusable {
		t.Fatal(s.Fits(at), s.Fits(other))
	}
	if err := s.Shutdown(func() {}); err != nil || s.Fits(at) != tunnel.CodeWithdrawn {
		t.Fatal(err, s.Fits(at))
	}
}
