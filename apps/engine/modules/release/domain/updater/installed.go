package updater

import release "github.com/legrch/farol/apps/engine/modules/release/domain"

// Slot is the build the installed slot holds after this many exchanges of an
// apply or a rollback: each one swaps the build the action found there with the
// other one. A recover request starts from an interrupted swap, so it names
// none.
func Slot(r release.HelperRequest, exchanges int) (release.HelperBuild, bool) {
	found, other := r.Source, r.Target
	switch r.Action {
	case "apply":
	case "rollback":
		found, other = r.Target, r.Source
	default:
		return release.HelperBuild{}, false
	}
	if exchanges%2 == 1 {
		return other, true
	}
	return found, true
}
