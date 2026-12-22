//go:build darwin

package filesystem

import "golang.org/x/sys/unix"

func renameExchange(from int, name string, to int, target string) error {
	return unix.RenameatxNp(from, name, to, target, unix.RENAME_SWAP)
}

func renameExclusive(from int, name string, to int, target string) error {
	return unix.RenameatxNp(from, name, to, target, unix.RENAME_EXCL|unix.RENAME_NOFOLLOW_ANY)
}
