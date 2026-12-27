package capability

import "context"

// Image is an app that runs from a private copy of the installed image, as the
// desktop told it: the copy's app directory and executable, and the
// farol.tree-digest/v2 that was authenticated for the image. Program is what is
// run from it, which has to lie in Directory.
type Image struct{ Directory, Executable, Digest, Program string }

// InstalledImage is the owner of the authenticated private copy of the
// installed image from which an updated app runs its executables.
type InstalledImage interface {
	// Recheck reads the whole copy again and fails where it is not the one
	// that was authenticated, or where the path or the digest is not known.
	// The caller's context bounds it. Every call reads anew.
	Recheck(context.Context, Image) error
}
