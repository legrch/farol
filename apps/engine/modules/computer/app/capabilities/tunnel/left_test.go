package tunnel

import (
	"slices"
	"testing"
)

func TestTheOwnerOfTheHostProvesThatNoClientIsLeft(t *testing.T) {
	s := serve(t)
	s.Place(at.Root, named{
		home: at.Home,
		temp: at.Temp,
	})
	if err := s.Left(t.Context()); err != nil || !slices.Equal(s.owner.said(), []string{"left"}) {
		t.Fatal(err, s.owner.said())
	}
}
