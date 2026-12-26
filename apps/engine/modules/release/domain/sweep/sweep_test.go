package sweep

import (
	"strings"
	"testing"
)

var (
	digest    = strings.Repeat("a", 64)
	operation = strings.Repeat("b", 32)
)

func TestOnlyAnOperationThatIsOverGivesItsImageUp(t *testing.T) {
	for phase, want := range map[string]bool{
		"completed": true, "cancelled": true, "cancel_completed": true, "rolled_back": true, "rollback_completed": true,
		"prepared": false, "predecessor_saved": false, "new_installed": false, "verified": false, "rollback_started": false,
		"launch_requested": false, "cancel_launch_requested": false, "rollback_launch_requested": false, "": false,
	} {
		if got := (Image{Folder: operation, Name: "previous.app", Phase: phase}).Over(); got != want {
			t.Errorf("%q: %v", phase, got)
		}
	}
	if !(Image{Folder: Captures, Name: digest}).Over() {
		t.Error("a capture waits for an operation")
	}
}

func TestTheRunningBuildKeepsOnlyItsLiveCapture(t *testing.T) {
	live := Image{Folder: Captures, Name: digest, Build: "build"}
	retired := live
	retired.Retired = ".spent-c"
	other := live
	other.Name, other.Build = strings.Repeat("d", 64), "other"
	bundle := Image{Folder: operation, Name: "previous.app"}
	for name, test := range map[string]struct {
		image      Image
		needs, own bool
	}{
		"its own": {live, false, true}, "its own, retired": {retired, false, false},
		"another capture": {other, true, false}, "a bundle": {bundle, true, false},
	} {
		if Needs([]Image{test.image}, "build") != test.needs || test.image.Own(digest) != test.own {
			t.Error(name)
		}
	}
	again := live
	again.Name = other.Name
	if !Needs([]Image{live, again}, "build") || Needs([]Image{live, retired}, "build") || Needs(nil, "build") {
		t.Error("two captures say they are the running build")
	}
}

func TestAnImageIsLookedForByEveryNameItHad(t *testing.T) {
	live := Image{Folder: Captures, Name: digest}
	retired := live
	retired.Retired = ".spent-c"
	replaced := retired
	replaced.Again = true
	atName, atRetired := "/p/"+live.Path()+"/Farol.app", "/p/"+retired.Path()+"/Farol.app"
	for name, test := range map[string]struct {
		image Image
		path  string
		want  bool
	}{
		"live": {live, atName, true}, "live, another": {live, atRetired, false},
		"retired, its old name": {retired, atName, true}, "retired": {retired, atRetired, true},
		"replaced, its old name": {replaced, atName, false}, "replaced": {replaced, atRetired, true},
	} {
		if test.image.UsedBy([]string{"/elsewhere", test.path}) != test.want {
			t.Error(name)
		}
	}
	if live.UsedBy(nil) {
		t.Error("used by nothing")
	}
}

func TestAConfigurationNamesAnImageByItsOperationOrDigest(t *testing.T) {
	bundle, capture := Image{Folder: operation, Name: "previous.app"}, Image{Folder: Captures, Name: digest}
	retired := capture
	retired.Retired = ".spent-c"
	replaced := retired
	replaced.Again = true
	for name, test := range map[string]struct {
		image Image
		text  string
		want  bool
	}{
		"an operation": {bundle, "command = " + operation, true}, "another operation": {bundle, digest, false},
		"a capture": {capture, digest, true}, "the folder only": {capture, Captures, false},
		"the retired name alone": {retired, ".spent-c/Farol.app", true}, "the old name": {retired, digest, true},
		"the name leads to another": {replaced, digest, false}, "the retired name": {replaced, ".spent-c/Farol.app", true},
	} {
		if test.image.NamedIn(test.text) != test.want {
			t.Error(name)
		}
	}
}

func TestEachImageHasTheDigestOfTheBuildItIs(t *testing.T) {
	for phase, wants := range map[string]map[string]string{
		// staged.app is the old one if the helper ended right after the exchange.
		"completed": {"previous.app": "source", "staged.app": "source", "launch-Farol.app": "target"},
		"cancelled": {"staged.app": "target"},
		// previous.app is the new one if it ended right after the exchange back.
		"rolled_back": {"previous.app": "target", "failed.app": "target", "staged.app": "target", "launch-Farol.app": "target"},
	} {
		for name, want := range wants {
			if got := (Image{Folder: operation, Name: name, Phase: phase}).Recorded("source", "target"); got != want {
				t.Error(phase, name, got)
			}
		}
	}
	if got := (Image{Folder: Captures, Name: digest}).Recorded("source", "target"); got != digest {
		t.Error(got)
	}
}

func TestBundlesAreExactNames(t *testing.T) {
	if got := strings.Join(Bundles(), " "); got != "previous.app failed.app staged.app launch-Farol.app" {
		t.Error(got)
	}
}
