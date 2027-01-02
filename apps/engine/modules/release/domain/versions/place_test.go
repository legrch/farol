package versions

import "testing"

func TestPlaceAdmitsOnlyTheProductionStateDirectoryOfTheHome(t *testing.T) {
	const profile = "/Users/owner/Library/Application Support/io.github.legrch.farol"
	for _, test := range []struct {
		name  string
		home  string
		state string
		want  string
	}{
		{"production", "/Users/owner", profile + "/farol-state", profile},
		{"dev", "/Users/owner", profile + ".dev/farol-state", ""},
		{"owner preview", "/Users/owner", profile + ".owner-preview/farol-state", ""},
		{"another home", "/Users/other", profile + "/farol-state", ""},
		{"relative home", "Users/owner", profile[1:] + "/farol-state", ""},
		{"relative state", "/Users/owner", profile[1:] + "/farol-state", ""},
		{"dot dot in state", "/Users/owner", profile + "/x/../farol-state", ""},
		{"dot dot in home", "/Users/x/..", "/Users/x/../Library/Application Support/" + bundle + "/farol-state", ""},
		{"trailing slash of state", "/Users/owner", profile + "/farol-state/", ""},
		{"trailing slash of home", "/Users/owner/", profile + "/farol-state", ""},
		{"engine alone", "/Users/owner", "/tmp/engine/farol-state", ""},
		{"profile itself", "/Users/owner", profile, ""},
		{"root home", "/", "/Library/Application Support/" + bundle + "/farol-state", ""},
		{"empty", "", "", ""},
	} {
		got, ok := Place("darwin", test.home, test.state)
		if got != test.want || ok != (test.want != "") {
			t.Errorf("%s: %q %t", test.name, got, ok)
		}
	}
}

func TestPlaceAnswersOnlyOnMacOS(t *testing.T) {
	const state = "/Users/owner/Library/Application Support/" + bundle + "/farol-state"
	for _, goos := range []string{"linux", "windows", ""} {
		if profile, ok := Place(goos, "/Users/owner", state); ok || profile != "" {
			t.Fatal(goos, profile)
		}
	}
}
