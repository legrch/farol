package repo

import "github.com/legrch/farol/modules/computer/domain/authority"

// FolderRoots measures the directory at a saved root.
type FolderRoots interface {
	// Identity is the device and inode of the directory at root. It is false
	// where no directory can be measured there; a link is not followed.
	Identity(root string) (authority.RootIdentity, bool)
	// Reachable reports that root is still the canonical path of what stands
	// there: nothing on the way to it became a link or another spelling.
	Reachable(root string) bool
}
