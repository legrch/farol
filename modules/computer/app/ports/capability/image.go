package capability

import "context"

// InstalledImage is the owner of the authenticated private copy of the
// installed image from which an updated app runs its executables.
type InstalledImage interface {
	// Recheck fails where the copy is not the one that was authenticated.
	Recheck(context.Context) error
}
