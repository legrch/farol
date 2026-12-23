package lifecycle

import "golang.org/x/sys/unix"

// publish gives a written marker its name, and never over an entry that has it.
func publish(dir int, temporary, name string) error {
	return unix.RenameatxNp(dir, temporary, dir, name, unix.RENAME_EXCL|unix.RENAME_NOFOLLOW_ANY)
}
