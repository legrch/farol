package admission

import (
	"errors"
	"sync/atomic"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestNewOwnerRefusesMissingStoreAndInvalidTaskID(t *testing.T) {
	_, m := filesystemFixture(t)
	if _, err := New(m, "task", nil); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal(err)
	}
	if _, err := New(nil, "task", &atomic.Pointer[task.Standing]{}); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal(err)
	}
	if _, err := New(m, "", &atomic.Pointer[task.Standing]{}); !errors.Is(err, domain.ErrInvalid) {
		t.Fatal(err)
	}
}
