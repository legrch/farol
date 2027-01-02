package codex

import "testing"

func TestOnlyAnIntactSignatureThatMatchedIsOpenAI(t *testing.T) {
	for _, unsupported := range []bool{false, true} {
		for _, verified := range []bool{false, true} {
			for _, trusted := range []bool{false, true} {
				for _, team := range []string{"", "2DC432GLL2", "OTHER"} {
					i := Inspection{
						Unsupported: unsupported,
						Verified:    verified,
						Trusted:     trusted,
						Team:        team,
					}
					got := Classify(i)
					if (got == SignedByOpenAI) != (!unsupported && verified && trusted) {
						t.Errorf("%+v: %q", i, got)
					}
				}
			}
		}
	}
	for i, want := range map[Inspection]Origin{
		{}:                  Unsigned,
		{Unsupported: true}: UnknownOrigin,
		{Unfinished: true}:  UnknownOrigin,
		{
			Unfinished: true,
			Verified:   true,
			Trusted:    true,
		}: UnknownOrigin,
		{Verified: true}: UnknownOrigin,
		{Team: "OTHER"}:  UnknownOrigin,
		{Trusted: true}:  UnknownOrigin,
		{
			Verified: true,
			Team:     "OTHER",
		}: OtherTeam,
		{
			Verified: true,
			Team:     "2DC432GLL2",
		}: OtherTeam,
	} {
		if got := Classify(i); got != want {
			t.Errorf("%+v: %q", i, got)
		}
	}
}
