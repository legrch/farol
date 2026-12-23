package mutation

import "golang.org/x/sys/unix"

// moveAside renames a file between two held directories and never replaces one.
func moveAside(from int, name string, to int) error {
	return unix.RenameatxNp(from, name, to, name, unix.RENAME_EXCL|unix.RENAME_NOFOLLOW_ANY)
}
