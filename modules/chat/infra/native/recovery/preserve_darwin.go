//go:build darwin

package recovery

import "golang.org/x/sys/unix"

// renameArchive never replaces a name and follows no link.
func renameArchive(parent int, chat, archive string) error {
	return unix.RenameatxNp(parent, chat, parent, archive, unix.RENAME_EXCL|unix.RENAME_NOFOLLOW_ANY)
}
