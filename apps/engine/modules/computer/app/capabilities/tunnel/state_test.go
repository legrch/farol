package tunnel

import "testing"

func TestStateReadsTheCurrentOwner(t *testing.T) {
	s := serve(t)
	s.owned()
	s.owner.state.Running = true
	if got := s.State(); got != s.owner.state {
		t.Fatal(got)
	}
}
