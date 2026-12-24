//go:build darwin || linux

package handoff_test

import (
	"testing"
	"time"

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

// unapprove is the owner taking the route away: no connector, and no write.
func (m *machine) unapprove() {
	m.t.Helper()
	m.disconnect()
	m.decide("computer.update-access", "access", map[string]any{"workspaceId": m.folder, "access": "read"})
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
	m.reached(1, 2, 0, 2)
}

// ended waits until the owner's list, by itself, tells that the turn ended so and
// offers no stop of it. Nothing but the list is asked.
func (m *machine) ended(at wire.TaskHandoffMutation, how string) {
	m.t.Helper()
	var rows []wire.TaskHandoffOwnedRow
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		rows = ok[wire.TaskHandoffOwnedList](m.engine.line, "task.owner.list", "TaskHandoffOwnedList", wire.Empty{}, "").Rows
		if len(rows) == 1 && rows[0].TaskId == at.TaskId && !rows[0].CanStop &&
			(rows[0].Lifecycle == how || text(rows[0].ReportedLifecycle) == how) {
			return
		}
	}
	m.t.Fatalf("the list alone did not tell %s: %+v reported %s", how, rows, text(rows[0].ReportedLifecycle))
}

// The folder's switch from on to a stopped task: a task handed off, Codex asking
// its owner for an approval, the connector disconnected over the running task,
// the owner's stop, and its end told by the list.
func TestTheOwnersFolderSwitchFromOnToAStoppedTask(t *testing.T) {
	t.Parallel()
	m := ready(t, control)
	made := m.create("create-1", "goal")
	// Codex asks, and Farol answers for nobody: the owner answers in Codex, and
	// the task reads as running meanwhile.
	m.codex.askApproval(t, threadOf(made))
	m.is(made, "create-1", "running")
	if m.codex.answered() != 0 {
		t.Fatal("an approval was answered for the owner")
	}
	m.owned(made, "create-1", "running", true)

	// Disconnect stops no work: the turn runs on, and can be stopped.
	m.disconnect()
	m.owned(made, "create-1", "running", true)
	m.reached(1, 1, 0, 0)

	if stopped := m.ownerStops(made, "create-1", "owner-stop-1"); !stopped.Requested || stopped.Receipt.State != "known" {
		t.Fatalf("stop %+v", stopped)
	}
	m.reached(1, 1, 0, 1)
	m.codex.interrupt(t, threadOf(made))
	m.ended(made, "interrupted")
}

// The switch turned off over a running task leaves the owner's stop. The list
// alone does not learn of its end: the client that stored what the turn reports
// is of the route that was cleared, and the one that only stops stores nothing.
// Asking the same stop again reads Codex, and then the list tells it.
func TestAStopWithTheFolderSwitchedOffIsSeenToEndByARepeatAlone(t *testing.T) {
	t.Parallel()
	m := ready(t, control)
	made := m.create("create-1", "goal")
	m.disconnect()
	m.decide("host.clear-codex-tasks", "clearCodexRoute", map[string]any{})
	m.owned(made, "create-1", "running", true)
	if stopped := m.ownerStops(made, "create-1", "owner-stop-1"); !stopped.Requested || stopped.Receipt.State != "known" {
		t.Fatalf("stop %+v", stopped)
	}
	m.codex.interrupt(t, threadOf(made))
	if row := m.owned(made, "create-1", "running", false); !row.CancelRequested {
		t.Fatalf("after the stop %+v", row)
	}
	if stopped := m.ownerStops(made, "create-1", "owner-stop-1"); !stopped.Ended {
		t.Fatalf("the same stop later %+v", stopped)
	}
	m.owned(made, "create-1", "interrupted", false)
	m.reached(1, 1, 0, 1)
}

// A folder approved for seeing only starts nothing, whatever the launch allows.
func TestAFolderForSeeingOnlyStartsNoTask(t *testing.T) {
	t.Parallel()
	m := newMachine(t, control)
	m.seeOnly = true
	m.start()
	m.approve()
	m.connect()
	projects := ok[wire.TaskHandoffCatalogue](m.chat, "task.handoff.catalogue", "TaskHandoffCatalogue", wire.Empty{}, "").Projects
	if len(projects) != 1 || !projects[0].See || projects[0].Control {
		t.Fatalf("projects %+v", projects)
	}
	outcome := m.chat.call("task.handoff.create", m.creating("goal"), "create-1")
	if outcome.Status == "ok" || outcome.Status == "unknown" {
		t.Fatal(outcome.Status, " ", string(outcome.Data))
	}
	m.reached(0, 0, 0, 0)
}
