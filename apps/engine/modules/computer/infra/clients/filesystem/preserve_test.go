//go:build darwin || linux

package filesystem

import (
	"errors"
	"testing"

	"golang.org/x/sys/unix"
)

// A group decides something where the mode treats it unlike everyone else, or
// runs the file as that group.
func TestGroupDecides(t *testing.T) {
	for mode, decides := range map[uint32]bool{
		0600:  false,
		0644:  false,
		0666:  false,
		0640:  true,
		0660:  true,
		0604:  true,
		02644: true,
	} {
		if groupDecides(keptMetadata{mode: mode}) != decides {
			t.Errorf("mode %o decides %v", mode, !decides)
		}
	}
}

// Only a volume or kernel that cannot take an attribute lets a description go;
// any other failure refuses the edit.
func TestCannotHold(t *testing.T) {
	for _, err := range []error{unix.ENOTSUP, unix.EPERM, unix.EACCES, unix.ENOSPC, unix.E2BIG} {
		if !cannotHold(err) {
			t.Error("kept a description that cannot be held:", err)
		}
	}
	for _, err := range []error{unix.EIO, unix.EBADF, unix.EROFS, errors.New("other")} {
		if cannotHold(err) {
			t.Error("dropped a description on", err)
		}
	}
}
