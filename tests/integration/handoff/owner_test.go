//go:build darwin || linux

package handoff_test

import (
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// owned is the one row the owner's window is told, over the host pipe.
func (m *machine) owned(at wire.TaskHandoffMutation, dispatch, lifecycle string, canStop bool) wire.TaskHandoffOwnedRow {
	m.t.Helper()
	rows := ok[wire.TaskHandoffOwnedList](m.engine.line, "task.owner.list", "TaskHandoffOwnedList", wire.Empty{}, "").Rows
	if len(rows) != 1 || rows[0].TaskId != at.TaskId || text(rows[0].DispatchId) != dispatch || rows[0].Lifecycle != lifecycle ||
		rows[0].CanStop != canStop || rows[0].Folder != m.project || rows[0].ReportedLifecycle != nil {
		m.t.Fatalf("owned %+v, want %s %s %t", rows, dispatch, lifecycle, canStop)
	}
	return rows[0]
}

func (m *machine) ownerStops(at wire.TaskHandoffMutation, dispatch, operation string) wire.TaskHandoffStopped {
	m.t.Helper()
	return ok[wire.TaskHandoffStopped](m.engine.line, "task.owner.stop", "TaskHandoffStopped", stopping(at, dispatch), operation)
}

// A launch without the rights publishes no proof. The engine's own check still
// lets its owner stop what an earlier launch left running.
func TestTheOwnerStopsATaskOfAnEarlierLaunchOnceCodexIsChecked(t *testing.T) {
	t.Parallel()
	m := ready(t, control)
	made := m.create("create-1", "goal")
	m.rights = ""
	let := m.answers()
	m.restart("killed")
	// Nothing is remembered and nothing checked: the list says Farol will try.
	m.owned(made, "create-1", "running", true)
	m.proves(let)
	m.owned(made, "create-1", "running", true)
	if stopped := m.ownerStops(made, "create-1", "owner-stop-1"); !stopped.Requested || stopped.Receipt.State != "known" {
		t.Fatalf("stop %+v", stopped)
	}
	m.codex.interrupt(t, threadOf(made))
	if stopped := m.ownerStops(made, "create-1", "owner-stop-1"); !stopped.Ended {
		t.Fatalf("the same stop later %+v", stopped)
	}
	m.owned(made, "create-1", "interrupted", false)
	m.reached(1, 1, 0, 1)
}

// unapprove is the owner taking the route away: no connector, and no write.
func (m *machine) unapprove() {
	m.t.Helper()
	m.disconnect()
	m.decide("computer.update-access", "access", map[string]any{
		"workspaceId": m.folder,
		"access":      "read",
	})
}

// The owner stops a task whose route they withdrew, sees it end, and finds the
// approved route working as before. Twice, so that the clients of the full and
// of the stop-only selection take each other's place in one lifetime.
func TestTheOwnerStopsATaskWhoseRouteWasWithdrawn(t *testing.T) {
	t.Parallel()
	m := ready(t, control)
	made := m.create("create-1", "goal")
	m.owned(made, "create-1", "running", true)
	m.unapprove()

	m.owned(made, "create-1", "running", true)
	joined := m.codex.connections()
	if stopped := m.ownerStops(made, "create-1", "owner-stop-1"); !stopped.Requested || stopped.Receipt.State != "known" || stopped.Ended {
		t.Fatalf("stop %+v", stopped)
	}
	if m.codex.connections() == joined {
		t.Fatal("the stop went over the connection of the withdrawn route")
	}
	m.reached(1, 1, 0, 1)
	m.codex.interrupt(t, threadOf(made))
	if stopped := m.ownerStops(made, "create-1", "owner-stop-1"); !stopped.Ended {
		t.Fatalf("the same stop later %+v", stopped)
	}
	m.owned(made, "create-1", "interrupted", false)
	m.reached(1, 1, 0, 1)

	m.restore()
	m.is(made, "create-1", "interrupted")
	m.mutation("task.handoff.continue", following(made, "create-1", "next"), "continue-1", "ok")
	m.owned(made, "continue-1", "running", true)
	m.unapprove()

	m.owned(made, "continue-1", "running", true)
	if stopped := m.ownerStops(made, "continue-1", "owner-stop-2"); !stopped.Requested || stopped.Receipt.State != "known" {
		t.Fatalf("second stop %+v", stopped)
	}
	m.codex.interrupt(t, threadOf(made))
	if stopped := m.ownerStops(made, "continue-1", "owner-stop-2"); !stopped.Ended {
		t.Fatalf("the second stop later %+v", stopped)
	}
	m.owned(made, "continue-1", "interrupted", false)
	m.reached(1, 2, 0, 2, 1)
}

// After a restart with the route gone and its folder no longer approved, Stop is
// offered and looks for the shared server. This engine finds no Codex, so it says
// so, and nothing is stored or sent.
func TestTheOwnersStopAfterARestartThatFindsNoCodexStoresNothing(t *testing.T) {
	t.Parallel()
	m := ready(t, control)
	made := m.create("create-1", "goal")
	m.unshare()
	m.unapprove()
	m.restart("killed")
	m.owned(made, "create-1", "running", true)
	for range 2 {
		outcome := m.engine.call("task.owner.stop", stopping(made, "create-1"), "owner-stop-1")
		if outcome.Status == "ok" || outcome.Status == "unknown" || text(outcome.Code) != "TASK_UNAVAILABLE" {
			t.Fatal("stop ", outcome.Status, " ", text(outcome.Code), " ", string(outcome.Data))
		}
	}
	if row := m.owned(made, "create-1", "running", true); row.CancelRequested {
		t.Fatalf("a stop was stored %+v", row)
	}
	m.reached(1, 1, 0, 0)
}
