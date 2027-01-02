// Package versions says where Farol's profile is when old versions in it may be
// removed.
package versions

import (
	"slices"
	"strings"
)

// bundle names the production application and its folder in Application Support.
const bundle = "io.github.legrch.farol"

// Place returns the profile folder of a launch on the operating system goos whose
// state directory is exactly the production one of its home. Both paths are
// compared as clean absolute paths; every other launch has none. Old versions
// are removed on macOS ("darwin") alone: on Linux a bind mount has the device
// number of the folder it covers, so the removal cannot tell it apart.
func Place(goos, home, state string) (profile string, ok bool) {
	rest, absolute := strings.CutPrefix(home, "/")
	if goos != "darwin" || !absolute || slices.ContainsFunc(strings.Split(rest, "/"), unclean) {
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
