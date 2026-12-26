package signature

import "testing"

func TestNoTeamIsPinned(t *testing.T) {
	if pin := Pinned(); pin.Set() || !pin.Takes("") || pin.Trusts("") || pin.Takes("TESTTEAM00") {
		t.Fatal("an unsigned build trusts a publisher")
	}
}

func TestAPinTakesOnlyItsOwnTeam(t *testing.T) {
	pin := Of("TESTTEAM00")
	if !pin.Set() || !pin.Takes("TESTTEAM00") || !pin.Trusts("TESTTEAM00") {
		t.Fatal("its own team is refused")
	}
	for _, team := range []string{"", "OTHERTEAM0", "testteam00", "TESTTEAM00 "} {
		if pin.Takes(team) || pin.Trusts(team) {
			t.Errorf("%q is taken", team)
		}
	}
	// A pin with a slip in it is no reason to trust the same slip elsewhere, nor
	// to go back to unsigned packages.
	if slip := Of("testteam00"); slip.Takes("testteam00") || slip.Takes("") {
		t.Error("a pin that is no team trusts somebody")
	}
}
