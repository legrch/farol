//go:build darwin || linux

package handoff_test

import (
	"strings"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestOwnerReleasesAnUnknownStartAfterAKill(t *testing.T) {
	m := ready(t, control)
	arrived, run := m.codex.delay("turn/start")
	asked := m.chat.ask("task.handoff.create", m.creating("goal"), "create-1")
	m.await(arrived, asked)
	defer run()
	m.replace("killed")
	m.refused("task.handoff.create", m.creating("another"), "create-2", "TASK_PROJECT_BUSY")
	only := func() wire.TaskHandoffOwnedRow {
		rows := ok[wire.TaskHandoffOwnedList](m.engine.line, "task.owner.list", "TaskHandoffOwnedList", wire.Empty{}, "").Rows
		if len(rows) != 1 {
			t.Fatal(rows)
		}
		return rows[0]
	}
	row := only()
	if row.CanStop || row.Release == nil || row.Release.OperationId != "create-1" || row.Release.TaskId != row.TaskId || row.Release.Binding == "" || row.Release.Revision == "" {
		t.Fatalf("no release for %+v", row)
	}
	target := *row.Release
	for _, change := range []func(*wire.TaskHandoffRelease){
		func(c *wire.TaskHandoffRelease) { c.Revision = "999999" },
		func(c *wire.TaskHandoffRelease) { c.Binding = strings.Repeat("a", 64) },
		func(c *wire.TaskHandoffRelease) { c.TaskId = "t-000000000000000000000000" },
		func(c *wire.TaskHandoffRelease) { c.OperationId = "other" },
	} {
		bad := target
		change(&bad)
		if got := m.engine.line.call("task.owner.release", bad, bad.OperationId); got.Status != "refused" {
			t.Fatal(got)
		}
	}
	release := func() wire.TaskHandoffReleased {
		return ok[wire.TaskHandoffReleased](m.engine.line, "task.owner.release", "TaskHandoffReleased", target, target.OperationId)
	}
	first := release()
	m.replace("killed")
	if again := release(); again != first {
		t.Fatal(again)
	}
	if got := only(); got.Release != nil || text(got.ReleasedAt) != first.ReleasedAt || m.operation("create-1").Receipt.State != "outcome_unknown" {
		t.Fatal(got)
	}
	m.mutation("task.handoff.create", m.creating("goal"), "create-1", "unknown")
	second := m.create("create-2", "another")
	m.create("create-2", "another")
	m.codex.finish(t, threadOf(second), "done")
	m.is(second, "create-2", "completed")
	run()
	made := wire.TaskHandoffMutation{TaskId: row.TaskId}
	m.is(made, "create-1", "running")
	m.refused("task.handoff.create", m.creating("third"), "create-3", "TASK_PROJECT_BUSY")
	if !m.ownerStops(made, "create-1", "stop-1").Requested {
		t.Fatal("no stop")
	}
	m.reached(2, 2, 0, 1)
}
