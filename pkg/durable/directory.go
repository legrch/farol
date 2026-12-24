//go:build darwin || linux

package durable

import (
	"errors"
	"os"
	"syscall"
)

// Directory makes the names in the directory at path durable. A link or
// anything else in the directory's place is refused, not followed.
func Directory(path string) error {
	directory, err := os.OpenFile(path, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	return errors.Join(directory.Sync(), directory.Close())
}
