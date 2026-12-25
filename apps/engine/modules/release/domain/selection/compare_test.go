package selection

import "testing"

func TestPrecedesNeedsALaterVersionAndAGreaterBuild(t *testing.T) {
	installed := Installed{Version: "0.5.9", BuildVersion: "9"}
	for _, tc := range []struct {
		version, build string
		want           bool
	}{{"0.5.10", "10", true}, {"0.5.10", "9", false}, {"0.5.9", "10", false}, {"0.5.8", "10", false}, {"0.5", "10", false}} {
		if got := installed.Precedes(Manifest{Version: tc.version, BuildVersion: tc.build}); got != tc.want {
			t.Fatalf("%s build %s: %t", tc.version, tc.build, got)
		}
	}
	// A build without a number precedes nothing.
	if (Installed{Version: "0.5.9"}).Precedes(Manifest{Version: "0.5.10", BuildVersion: "10"}) {
		t.Fatal("a build without a number was updated")
	}
}

func TestAnUnknownChannelHoldsNothing(t *testing.T) {
	if Channel("beta").Holds("0.5.9") || Channel("").Holds("0.5.9-owner.beta.1") {
		t.Fatal("an unknown channel holds a version")
	}
}
