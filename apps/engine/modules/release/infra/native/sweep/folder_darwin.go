package sweep

import "golang.org/x/sys/unix"

// within opens a folder in the opened one, not through a link. Every volume that is
// mounted has a number of its own here.
func within(in int, name string) (int, error) {
	return unix.Openat(in, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
}
