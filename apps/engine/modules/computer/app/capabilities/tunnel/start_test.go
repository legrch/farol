package tunnel

import (
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

func TestAClientIsStartedByTheOwnerOfTheHost(t *testing.T) {
	s := serve(t)
	s.Place(at.Root, named{home: at.Home, temp: at.Temp})
	if _, err := s.Start(t.Context(), client.TunnelStart{}); err != nil || !slices.Equal(s.owner.said(), []string{"start"}) {
		t.Fatal(err, s.owner.said())
	}
}
