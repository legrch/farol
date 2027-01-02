// Package versions says where Farol's profile is when old versions in it may be
// removed.
package versions

import (
	"slices"
	"strings"
)

// bundle names the production application and its folder in Application Support.
const bundle = "io.github.legrch.farol"

// Place returns the profile folder of a launch whose state directory is exactly
// the production one of its home. Both paths are compared as clean absolute
// paths; every other launch has none.
func Place(home, state string) (profile string, ok bool) {
	rest, absolute := strings.CutPrefix(home, "/")
	if !absolute || slices.ContainsFunc(strings.Split(rest, "/"), unclean) {
		return "", false
	}
	profile = home + "/Library/Application Support/" + bundle
	if state != profile+"/farol-state" {
		return "", false
	}
	return profile, true
}

// unclean is a part that no clean path holds.
func unclean(part string) bool {
	return part == "" || part == "." || part == ".."
}
