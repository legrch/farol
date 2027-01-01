package publication

import "testing"

func TestReachesRequiresAReachProvider(t *testing.T) {
	s, _ := restarted(t)
	if !s.way.Reaches() || (Owners{}).Reaches() {
		t.Fatal("reaches")
	}
}
