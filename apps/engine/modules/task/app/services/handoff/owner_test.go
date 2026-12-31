package handoff

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

func TestTheOwnerSeesTheirTasksWhateverIsGranted(t *testing.T) {
	e := start(t)
	id := e.created("op")
	way := &handofffixture.OwnerWay{E: e.Engine}
	o := e.switchedOff().owner(way)
	rows, err := o.List(context.Background())
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	if r := rows[0]; r.TaskID != id || r.DispatchID != "op" || r.Lifecycle != task.Running || r.Folder != "/fixture/project" || r.StartedAt != 1 || r.SeenAt != 1 || !r.CanStop {
		t.Fatal(r)
	}
	// No way, no stop, but the row stays.
	way.Gone = true
	if rows, err := o.List(context.Background()); err != nil || len(rows) != 1 || rows[0].CanStop {
		t.Fatal(rows, err)
	}
	// Nor without the proof of an interrupt, or once a stop was asked.
	way.Gone, e.Grant.Capabilities.Cancel = false, false
	if rows, err := o.List(context.Background()); err != nil || rows[0].CanStop {
		t.Fatal(rows, err)
	}
	e.Grant.Capabilities.Cancel = true
	if _, err := o.Stop(context.Background(), pressing(id, "stop")); err != nil {
		t.Fatal(err)
	}
	if rows, err := o.List(context.Background()); err != nil || !rows[0].CancelRequested || rows[0].CanStop {
		t.Fatal(rows, err)
	}
}
