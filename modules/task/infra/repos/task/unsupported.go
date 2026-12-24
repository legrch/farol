//go:build !darwin && !linux

package task

import "github.com/legrch/farol/modules/task/domain/task"

func openFilesystemStorage(FilesystemRoot) (filesystemStorage, error) {
	return nil, task.ErrUnavailable
}

func peekImage(FilesystemRoot) ([]byte, error) { return nil, task.ErrUnavailable }
