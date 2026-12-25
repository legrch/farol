//go:build !darwin && !linux

package task

import "github.com/legrch/farol/apps/engine/modules/task/domain/task"

func openFilesystemStorage(FilesystemRoot) (filesystemStorage, error) {
	return nil, task.ErrUnavailable
}

func peekImage(FilesystemRoot) ([]byte, bool, error) { return nil, false, task.ErrUnavailable }
