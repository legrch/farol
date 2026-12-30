package task

import (
	"errors"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func classifiedRead(err error) error {
	if errors.Is(err, task.ErrNotFound) {
		return task.ErrNotFound
	}
	return task.ErrUnknown
}
