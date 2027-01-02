package admission

import (
	"errors"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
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
