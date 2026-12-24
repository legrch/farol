//go:build !darwin && !linux

package task

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestUnsupportedPlatformRefusesStorageBeforeAnyEffect(t *testing.T) {
	s, err := openFilesystemStorage(FilesystemRoot{})
	if s != nil || !errors.Is(err, task.ErrUnavailable) {
		t.Fatal(s, err)
	}
}
