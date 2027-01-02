package admission

import (
	"errors"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

func TestSelectBindsTheOwnersTaskAndRoundTripsSelection(t *testing.T) {
	_, m := filesystemFixture(t)
	o, _ := New(m, "task", &taskrepo.Standing{})
	foreign := ownerSelection()
	foreign.TaskID = "other"
	if r, err := o.Select(foreign); r != nil || !errors.Is(err, domain.ErrIdentity) {
		t.Fatal(r, err)
	}
	var nilOwner *Capability
	if _, err := nilOwner.Select(ownerSelection()); !errors.Is(err, domain.ErrIdentity) {
		t.Fatal(err)
	}
	r, err := o.Select(ownerSelection())
	if err != nil || r.Selection() != ownerSelection() {
		t.Fatal(r, err)
	}
}
