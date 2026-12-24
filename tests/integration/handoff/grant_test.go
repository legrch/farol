//go:build darwin || linux

package handoff_test

import (
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// withdraw asks for a change and takes write access from the folder, which ends the
// route, once Codex holds the answer to vendor. The MCP process hears that its
// connector stops, Codex answers after that, and the process leaves with its last
// answer, which is given back: nil where none came.
func (m *machine) withdraw(vendor, method string, body any, operation string) *wire.Response {
	m.t.Helper()
	arrived, release := m.codex.hold(vendor)
	// The process always watches; a watch sent after the change would wait for it.
	watching := m.chat.ask("computer.member.observe", wire.Empty{}, "")
	call := m.chat.ask(method, body, operation)
	<-arrived
	changing := m.engine.ask("computer.authority.change", asked("computer.update-access", "access", map[string]any{"workspaceId": m.folder, "access": "read"}), m.next("change"))
	if heard := <-watching; heard == nil || heard.Result == nil || !read[wire.ComputerMemberState](m.t, "ComputerMemberState", *heard.Result).Stopping {
		m.t.Fatal("the MCP process was not told to leave: ", told(heard))
	}
	release()
	last := <-call
	m.chat.ask("computer.member.leave", wire.ComputerMemberLeave{}, "")
	answer := <-changing
	if answer == nil || answer.Result == nil || answer.Result.Status != "ok" {
		m.t.Fatal("the withdrawal ", told(answer))
	}
	if made := read[wire.ComputerAuthorityChanged](m.t, "ComputerAuthorityChanged", *answer.Result); made.Status != "done" {
		m.t.Fatal("the withdrawal ", made.Status, " ", text(made.Code))
	}
	return last
}

// restore approves the same folder and route again.
func (m *machine) restore() {
	m.t.Helper()
	m.decide("computer.update-access", "access", map[string]any{"workspaceId": m.folder, "access": "write"})
	m.route(time.Hour)
	m.connect()
}

// The route goes before the turn is asked for, so there is no worker and there will
// be none under the withdrawn approval.
func TestARouteWithdrawnBeforeTheTurnStartsNoWorker(t *testing.T) {
	t.Parallel()
	for name, moment := range map[string]struct {
		vendor, repeat string
		threads        int
	}{
		// Nothing was stored, so the repeat is the first request of its name.
		"while Codex is qualified": {"model/list", "ok", 0},
		// The thread is there and the turn was kept back.
		"between the thread and the turn": {"thread/start", "refused", 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := ready(t, control)
			if last := m.withdraw(moment.vendor, "task.handoff.create", m.creating("goal"), "create-1"); last != nil && last.Result != nil && (last.Result.Status == "ok" || last.Result.Data != nil) {
				t.Fatal("a caller without a route was told ", told(last))
			}
			m.reached(moment.threads, 0, 0, 0)
			m.restore()
			again := m.chat.call("task.handoff.create", m.creating("goal"), "create-1")
			if again.Status != moment.repeat || again.Status == "refused" && text(again.Code) != "TASK_NOT_SENT" {
				t.Fatal("the repeat ", again.Status, " ", text(again.Code), " ", string(again.Data))
			}
			if again.Status == "refused" {
				m.create("create-2", "another goal") // The folder is free.
			}
			m.reached(moment.threads+1, 1, 0, 0)
		})
	}
}

// The route goes while Codex holds the answer to an effect it took. The effect is
// never told as refused, and it is not made again under the next route. A turn
// that Codex started is stored as known, and the next route still steers it.
func TestARouteWithdrawnDuringAnEffectRepeatsNothing(t *testing.T) {
	t.Parallel()
	for name, effect := range map[string]struct {
		method, vendor                       string
		body                                 func(*machine, wire.TaskHandoffMutation) any
		threads, turns, corrections, stopped int
	}{
		"create": {"task.handoff.create", "turn/start", func(m *machine, _ wire.TaskHandoffMutation) any { return m.creating("goal") }, 1, 1, 0, 0},
		"message": {"task.handoff.message", "turn/steer", func(_ *machine, at wire.TaskHandoffMutation) any {
			return following(at, "create-1", "correction")
		}, 1, 1, 1, 0},
		"continue": {"task.handoff.continue", "turn/start", func(_ *machine, at wire.TaskHandoffMutation) any {
			return following(at, "create-1", "next")
		}, 1, 2, 0, 0},
		"stop": {"task.handoff.stop", "turn/interrupt", func(_ *machine, at wire.TaskHandoffMutation) any {
			return stopping(at, "create-1")
		}, 1, 1, 0, 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := ready(t, control)
			var made wire.TaskHandoffMutation
			if name != "create" {
				made = m.create("create-1", "goal")
			}
			if name == "continue" {
				m.codex.finish(t, threadOf(made), "first answer")
				m.is(made, "create-1", "completed")
			}
			if last := m.withdraw(effect.vendor, effect.method, effect.body(m, made), "effect"); last != nil && last.Result != nil && (last.Result.Status != "unknown" || last.Result.Data != nil) {
				t.Fatal("a caller without a route was told ", told(last))
			}
			m.reached(effect.threads, effect.turns, effect.corrections, effect.stopped)
			m.restore()
			again := m.chat.call(effect.method, effect.body(m, made), "effect")
			if again.Status != "ok" && again.Status != "unknown" {
				t.Fatal("an effect that Codex took is told as ", again.Status, " ", text(again.Code))
			}
			if stored := m.operation("effect"); !stored.Accepted || stored.Receipt.State != "known" && stored.Receipt.State != "outcome_unknown" {
				t.Fatalf("operation %+v", stored)
			}
			m.reached(effect.threads, effect.turns, effect.corrections, effect.stopped)
			if name != "create" && name != "continue" {
				return
			}
			if stored := m.operation("effect"); stored.Receipt.State != "known" || text(stored.Receipt.Reference.TurnId) == "" {
				t.Fatalf("a turn Codex started is stored as %+v", stored)
			}
			started := read[wire.TaskHandoffMutation](t, "TaskHandoffMutation", again)
			m.mutation("task.handoff.message", following(started, "effect", "later"), "message-later", "ok")
			m.reached(effect.threads, effect.turns, effect.corrections+1, effect.stopped)
		})
	}
}

// The next approval of the same route shows and stops the task that runs.
func TestARenewedApprovalKeepsTheRunningTask(t *testing.T) {
	t.Parallel()
	m := ready(t, control)
	made := m.create("create-1", "goal")
	m.mutation("task.handoff.message", following(made, "create-1", "correction"), "message-1", "ok")
	m.disconnect()
	m.route(2 * time.Hour)
	m.connect()
	m.is(made, "create-1", "running")
	if stopped := m.stops(made, "create-1", "stop-1", "ok"); stopped.Receipt.State != "known" {
		t.Fatalf("stop %+v", stopped)
	}
	m.codex.interrupt(t, threadOf(made))
	m.is(made, "create-1", "interrupted")
	m.reached(1, 1, 1, 1)
}

// Another project is another binding: the task of the first one is as one that
// never was, and nothing of it is changed.
func TestAnotherProjectSeesNothingOfTheTask(t *testing.T) {
	t.Parallel()
	m := ready(t, control)
	made := m.create("create-1", "goal")
	first := m.projectID
	switchTo := func(project string) {
		m.disconnect()
		m.projectID = project
		m.codex.move(project)
		m.route(time.Hour)
		m.connect()
	}
	switchTo("22222222-2222-4222-8222-222222222222")
	if rows := ok[wire.TaskHandoffList](m.chat, "task.handoff.list", "TaskHandoffList", wire.TaskHandoffListRequest{}, "").Rows; len(rows) != 0 {
		t.Fatalf("list %+v", rows)
	}
	for method, body := range map[string]any{"status": wire.TaskHandoffStatusRequest{TaskId: made.TaskId},
		"result": wire.TaskHandoffResultRequest{TaskId: made.TaskId, DispatchId: "create-1"}, "operation": wire.TaskHandoffOperationRequest{OperationId: "create-1"}} {
		m.refused("task.handoff."+method, body, "", "TASK_NOT_FOUND")
	}
	m.refused("task.handoff.message", following(made, "create-1", "correction"), "message-1", "TASK_NOT_FOUND")
	m.refused("task.handoff.stop", stopping(made, "create-1"), "stop-1", "TASK_NOT_FOUND")
	switchTo(first)
	m.is(made, "create-1", "running")
	m.reached(1, 1, 0, 0)
}

// Another choice of Codex ends the route, and the owner's next approval gives the
// task back.
func TestAnotherHostGenerationNeedsAnotherApproval(t *testing.T) {
	t.Parallel()
	m := ready(t, control)
	made := m.create("create-1", "goal")
	m.disconnect()
	m.selectCodex("1.2.4")
	m.connect()
	m.refused("task.handoff.status", wire.TaskHandoffStatusRequest{TaskId: made.TaskId}, "", "TASK_UNAVAILABLE")
	m.refused("task.handoff.stop", stopping(made, "create-1"), "stop-1", "TASK_UNAVAILABLE")
	m.disconnect()
	m.route(time.Hour)
	m.connect()
	m.is(made, "create-1", "running")
	m.reached(1, 1, 0, 0)
}

// The next launch gives only the right to see.
func TestTheRightToSeeChangesNothing(t *testing.T) {
	t.Parallel()
	m := ready(t, control)
	made := m.create("create-1", "goal")
	m.rights = "see"
	m.replace("retired")
	m.is(made, "create-1", "running")
	for method, body := range map[string]any{"create": m.creating("another"), "message": following(made, "create-1", "correction"),
		"continue": following(made, "create-1", "next"), "stop": stopping(made, "create-1")} {
		if outcome := m.chat.call("task.handoff."+method, body, method); outcome.Status == "ok" || outcome.Status == "unknown" {
			t.Error(method, " ", outcome.Status, " ", text(outcome.Code))
		}
	}
	m.reached(1, 1, 0, 0)
}
