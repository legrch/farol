package admission

import (
	"errors"
	"sync/atomic"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestSelectBindsTheOwnersTaskAndRoundTripsSelection(t *testing.T) {
	_, m := filesystemFixture(t)
	o, _ := New(m, "task", &atomic.Pointer[task.Standing]{})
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
