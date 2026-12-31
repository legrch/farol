//go:build darwin || linux

package staging

import (
	"io/fs"
	"os"
	"syscall"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/pkg/durable"
)

// private makes the directory and takes back the access of others.
func private(directory string) error {
	if durable.Private(directory) != nil {
		return domain.ErrAttachmentStaging
	}
	return nil
}

// open follows no link and does not wait for a pipe in the file's place.
func open(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}

// create makes a new private file and refuses a name that exists.
func create(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
}

func owned(info fs.FileInfo) bool {
	held, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(held.Uid) == os.Geteuid()
}

// single reports a plain file of this user that has no second name.
func single(info fs.FileInfo) bool {
	held, ok := info.Sys().(*syscall.Stat_t)
	return ok && info.Mode().IsRegular() && uint64(held.Nlink) == 1 && owned(info)
}
