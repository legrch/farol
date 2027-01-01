package update

import "testing"

func TestNewer(t *testing.T) {
	installed := Release{"1.9.9", "99"}
	for _, tc := range []struct {
		offered Release
		want    bool
	}{
		{Release{"1.9.10", "100"}, true},
		{Release{"1.10.0", "100"}, true},
		{Release{"2.0.0", "100"}, true},
		{Release{"1.9.9", "100"}, false},
		{Release{"1.8.10", "100"}, false},
		{Release{"2.0.0", "99"}, false},
		{Release{"2.0.0", "98"}, false},
		{Release{"2.0.0-rc.1", "100"}, false},
		{Release{"2.00.0", "100"}, false},
		{Release{"2.0", "100"}, false},
		{Release{"2.0.x", "100"}, false},
		{Release{"2.0.0", ""}, false},
		{Release{"2.0.0", "1e3"}, false},
		{Release{"2.0.0", "0100"}, false},
		{Release{"2.0.0", "1000000000"}, false},
	} {
		if Newer(tc.offered, installed) != tc.want {
			t.Errorf("offered %+v, want %v", tc.offered, tc.want)
		}
	}
	for _, bad := range []Release{{"1.0", "1"}, {"1.2.3", "x"}, {"1.2.3", "0"}, {}} {
		if Newer(Release{"2.0.0", "100"}, bad) {
			t.Errorf("accepted unreadable installed release %+v", bad)
		}
	}
}

func TestPossible(t *testing.T) {
	for place, want := range map[Place]bool{
		{true, true, true, true, false}:  true,
		{false, true, true, true, false}: false,
		{true, false, true, true, false}: false,
		{true, true, false, true, false}: false,
		{true, true, true, false, false}: false,
		{true, true, true, true, true}:   false,
	} {
		if Possible(place) != want {
			t.Errorf("place %+v, want %v", place, want)
		}
	}
}

func TestInstall(t *testing.T) {
	for _, tc := range []struct {
		ended        Ended
		staged, want bool
	}{
		{Ended{0, true}, true, true},
		{Ended{0, false}, true, false},
		{Ended{3, true}, true, false},
		{Ended{0, true}, false, false},
	} {
		if Install(tc.ended, tc.staged) != tc.want {
			t.Errorf("exit %+v, staged %v, want %v", tc.ended, tc.staged, tc.want)
		}
	}
}
