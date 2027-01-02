package tunnel

import (
	"slices"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

func TestAProfileIsWrittenByTheOwnerOfTheHost(t *testing.T) {
	s := serve(t)
	s.Place(at.Root, named{
		home: at.Home,
		temp: at.Temp,
	})
	if err := s.Configure(t.Context(), clientport.TunnelConfiguration{}); err != nil || s.builds != 1 || !slices.Equal(s.owner.said(), []string{"configure"}) {
		t.Fatal(err, s.builds, s.owner.said())
	}
}
