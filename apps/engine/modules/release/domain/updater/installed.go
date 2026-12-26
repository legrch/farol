package updater

import release "github.com/legrch/farol/apps/engine/modules/release/domain"

// Slot is the build the installed slot holds after this many exchanges of an
// apply: each one swaps the build found there with the other one. A recover
// request starts from an interrupted swap, so it names none.
func Slot(r release.HelperRequest, exchanges int) (release.HelperBuild, bool) {
	if r.Action != "apply" {
		return release.HelperBuild{}, false
	}
	if exchanges%2 == 1 {
		return r.Target, true
	}
	return r.Source, true
}
