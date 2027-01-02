package admission

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
)

func TestNewOwnerRefusesMissingStoreAndInvalidTaskID(t *testing.T) {
	_, m := filesystemFixture(t)
	if _, err := New(m, "task", nil); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal(err)
	}
	if _, err := New(nil, "task", &taskrepo.Standing{}); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal(err)
	}
	if _, err := New(m, "", &taskrepo.Standing{}); !errors.Is(err, domain.ErrInvalid) {
		t.Fatal(err)
	}
}
