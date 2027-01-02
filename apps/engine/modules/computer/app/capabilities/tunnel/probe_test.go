package tunnel

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

func TestAFileIsAskedByTheOwnerOfTheHost(t *testing.T) {
	s := serve(t)
	s.Place(at.Root, named{
		home: at.Home,
		temp: at.Temp,
	})
	probed, err := s.Probe(t.Context(), tunnel.Selection{Path: "/picked"})
	if err != nil || probed.Version != "1.0.0" || s.owner.selected[0].Path != "/picked" {
		t.Fatal(probed, err)
	}
}
