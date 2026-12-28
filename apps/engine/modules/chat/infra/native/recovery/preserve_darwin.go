//go:build darwin

package recovery

import "github.com/legrch/farol/pkg/descriptor"

// renameArchive never replaces a name and follows no link.
func renameArchive(parent int, chat, archive string) error {
	return descriptor.RenameNew(parent, chat, archive)
}
