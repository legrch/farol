package sweep

import "golang.org/x/sys/unix"

// within opens a folder that is really in the opened one: what is mounted there is
// refused, also when it comes from the same disk and has its number.
func within(in int, name string) (int, error) {
	return unix.Openat2(in, name, &unix.OpenHow{
		Flags:   unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC,
		Resolve: unix.RESOLVE_NO_XDEV | unix.RESOLVE_NO_SYMLINKS,
	})
}
