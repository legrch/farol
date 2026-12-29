package tunnel

import "testing"

func TestStateReadsTheCurrentOwner(t *testing.T) {
	s := serve(t)
	s.owned()
	s.owner.state.Running = true
	got, err := s.State(t.Context(), StateQuery{})
	if err != nil || got.State != s.owner.state {
		t.Fatal(got, err)
	}
}
