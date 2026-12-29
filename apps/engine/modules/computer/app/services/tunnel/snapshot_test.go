package tunnel

import "testing"

// Every state says which of two is later.
func TestEveryStateCarriesARisingRevision(t *testing.T) {
	s := serve(t)
	last := uint64(0)
	for range 3 {
		s.owned()
		got := s.observe(ObserveQuery{}).State.Revision
		if got <= last {
			t.Fatal(got, last)
		}
		last = got
	}
}
