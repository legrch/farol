// Package recovery holds the native effects of Chat's closed-profile recovery
// maintenance: the exact namespace inventories, the Task directory claim, and
// the preserved archive and pending intent. It decides nothing; callers own
// selection, admission and the order of effects.
package recovery

import (
	"path/filepath"

	"github.com/legrch/farol/pkg/profile"
)

// Pending suffixes the selected root's name to form the sibling pending intent.
const Pending = ".empty-recovery.pending"

// PendingPath is the sibling intent of root. It leaves the original Go
// parent and Chat snapshots untouched while their strict inspection claims are
// held, and it is bound to this exact root name.
func PendingPath(root string) string {
	return filepath.Join(filepath.Dir(root), filepath.Base(root)+Pending)
}

// Preservation is the evidence of one preserved Chat: the archived Chat and
// its exact inventory, the fresh Chat that replaced it, and the pending intent.
type Preservation struct {
	Archive         profile.Root
	NewChat         profile.Root
	Files           map[string]File
	PendingDigest   [32]byte
	PendingIdentity File
}

// File is the exact identity of one preserved entry; directories carry no
// digest.
type File struct {
	Device, Inode  uint64
	Mode, OwnerUID uint32
	SHA256         [32]byte
}
