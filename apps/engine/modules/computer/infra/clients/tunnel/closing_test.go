//go:build unix

package tunnel

import (
	"slices"
	"testing"
)

// An announced stop that does not happen leaves what was seen meanwhile
// unconfirmed, and says nothing when nothing was seen.
func TestClosingAnnouncesAStop(t *testing.T) {
	h := newHarness(t, "leave")
	said := reported(h)
	h.supervisor.Closing(true)
	h.supervisor.Closing(false)
	h.ready()
	h.supervisor.Closing(true)
	h.supervisor.Closing(false)
	if got := said.said(); len(got) != 0 {
		t.Fatal(got)
	}
	h.supervisor.Closing(true)
	h.write("leave", "")
	if !eventually(func() bool { return len(said.said()) == 1 }) {
		t.Fatal(said.said())
	}
	h.supervisor.Closing(false)
	want := []string{"connector-anchor cleanup-unknown closing", "connector-tunnel exit closing"}
	if got := said.said(); !slices.Equal(got, want) {
		t.Fatal(got)
	}
}
