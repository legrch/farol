package fence

import "golang.org/x/sys/unix"

// publish takes the mutation name only if no other owner holds it.
func publish(dir int, temporary, name string) error {
	return unix.RenameatxNp(dir, temporary, dir, name, unix.RENAME_EXCL|unix.RENAME_NOFOLLOW_ANY)
}
