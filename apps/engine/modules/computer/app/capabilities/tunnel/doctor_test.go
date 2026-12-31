package tunnel

import (
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

func TestAProfileIsCheckedByTheOwnerOfTheHost(t *testing.T) {
	s := serve(t)
	s.Place(at.Root, named{home: at.Home, temp: at.Temp})
	if err := s.Doctor(t.Context(), client.TunnelDoctor{}); err != nil || !slices.Equal(s.owner.said(), []string{"doctor"}) {
		t.Fatal(err, s.owner.said())
	}
}
