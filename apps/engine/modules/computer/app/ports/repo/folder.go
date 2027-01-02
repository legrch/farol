package repo

import (
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// RootGone is a proven absence: nothing at the root, no directory there, or a
// link on the way to it. Every other failure of a measurement leaves unknown
// what stands there.
var RootGone = errors.New("folder root is gone")

// FolderRoots measures the directory at a saved root.
type FolderRoots interface {
	// IdentifyRoot is the device and inode of the directory at root; a link is not
	// followed.
	IdentifyRoot(root string) (authority.RootIdentity, error)
	// CheckRoot answers nil while root is still the canonical path of what
	// stands there: nothing on the way to it became a link or another spelling.
	CheckRoot(root string) error
}
