package updater

import release "github.com/legrch/farol/modules/release/domain"

// Untouched is the build the installed slot holds while no exchange has been
// asked for: an apply has not replaced its source yet, and a rollback has not
// replaced the target it was asked to leave. A recover request starts from an
// interrupted swap, so it names none.
func Untouched(r release.HelperRequest) (release.HelperBuild, bool) {
	switch r.Action {
	case "apply":
		return r.Source, true
	case "rollback":
		return r.Target, true
	}
	return release.HelperBuild{}, false
}
