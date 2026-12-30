package task

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestAFailedReadSaysOnlyThatNothingWasFoundOrKnown(t *testing.T) {
	if classifiedRead(task.ErrNotFound) != task.ErrNotFound || classifiedRead(errors.New("disk")) != task.ErrUnknown {
		t.Fatal("read classification")
	}
}
