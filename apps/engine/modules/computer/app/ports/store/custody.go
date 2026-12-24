package store

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// ScratchDirectoryCustody pins the original directory inode in one lifetime.
// It supplies no authority, durable admission or named-path guarantee.
type ScratchDirectoryCustody interface {
	Check(mutation.DirectoryIdentity) error
	Close() error
}

// ScratchFileCustody pins the original published inode, without granting
// authority or proving that a pathname still names it.
type ScratchFileCustody interface {
	Check(mutation.DirectoryIdentity) error
	Close() error
}
