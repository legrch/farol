//go:build !darwin && !linux

package task

import (
	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

func openFilesystemStorage(FilesystemRoot) (filesystemStorage, error) {
	return nil, domain.ErrUnavailable
}

func peekImage(FilesystemRoot) ([]byte, error) {
	return nil, domain.ErrUnavailable
}
