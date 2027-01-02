package tunnel

import (
	"testing"
)

func TestThePlaceNamesTheHostOfAStart(t *testing.T) {
	s := serve(t)
	s.Place(at.Root, named{
		home: at.Home,
		temp: at.Temp,
	})
	if host, known := s.hosted(); !known || host != at {
		t.Fatal(host, known)
	}
}
