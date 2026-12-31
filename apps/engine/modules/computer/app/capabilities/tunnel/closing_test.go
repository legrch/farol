package tunnel

import (
	"slices"
	"testing"
)

func TestClosingIsAnnouncedOnlyToAnOwner(t *testing.T) {
	s := serve(t)
	s.Closing(true)
	s.owned()
	s.Closing(true)
	s.Closing(false)
	if !slices.Equal(s.owner.closing, []bool{true, false}) {
		t.Fatal(s.owner.closing)
	}
}
