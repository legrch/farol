package reservation

import "testing"

func TestOnlyAKnownHoldStands(t *testing.T) {
	s, _ := open(t)
	var none *Capability
	if s.Stands(t.Context()) || none.Stands(t.Context()) || !none.Held(t.Context()) {
		t.Fatal("a hold was proved, or no owner let others in")
	}
	release, _ := s.HoldStart(t.Context())
	defer release()
	if !s.Stands(t.Context()) {
		t.Fatal("the hold does not stand")
	}
}
