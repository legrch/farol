package admission

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestNewOwnerRefusesMissingStoreAndInvalidTaskID(t *testing.T) {
	_, m := filesystemFixture(t)
	if _, err := New(nil, "task"); !errors.Is(err, task.ErrUnavailable) {
		t.Fatal(err)
	}
	if _, err := New(m, ""); !errors.Is(err, task.ErrInvalid) {
		t.Fatal(err)
	}
}
