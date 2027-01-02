//go:build darwin || linux

package handoff_test

import (
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// The journeys where the answer to a change of a task is lost, and where one
// operation is asked twice at once.

// runs are the ways on after a lost answer: in the same engine, and in the next
// one however the last one ended.
var runs = map[string]func(*machine){
	"in the same run":    func(*machine) {},
	"after a kill":       func(m *machine) { m.replace("killed") },
	"after a retirement": func(m *machine) { m.replace("retired") },
}

// A correction that Codex took is found in its turn by the operation's name.
func TestALostCorrectionIsFoundInItsTurn(t *testing.T) {
	t.Parallel()
	for how, on := range runs {
		t.Run(how, func(t *testing.T) {
			t.Parallel()
			m := ready(t, control)
			made := m.create("create-1", "goal")
			m.codex.drop("turn/steer")
			lost := m.mutation("task.handoff.message", following(made, "create-1", "correction"), "message-1", "unknown")
			if !lost.Accepted || lost.Receipt.State != "outcome_unknown" {
				t.Fatalf("lost %+v", lost)
			}
			on(m)
			m.is(made, "create-1", "running")
			if stored := m.operation("message-1"); stored.Receipt.State != "known" {
				t.Fatalf("operation %+v", stored)
			}
			m.mutation("task.handoff.message", following(made, "create-1", "correction"), "message-1", "ok")
			m.codex.finish(t, threadOf(made), "done")
			m.is(made, "create-1", "completed")
			m.reached(1, 1, 1, 0)
		})
	}
}

// A correction that Codex never showed stays unknown while its turn runs, and is
// never known once it ended. It is not sent again, and the task goes on.
func TestACorrectionCodexNeverShowedIsNeverKnown(t *testing.T) {
	t.Parallel()
	m := ready(t, control)
	made := m.create("create-1", "goal")
	arrived, _ := m.codex.delay("turn/steer")
	asked := m.chat.ask("task.handoff.message", following(made, "create-1", "correction"), "message-1")
	m.await(arrived, asked)
	m.codex.disconnect()
	if answer := <-asked; answer == nil || answer.Result == nil || answer.Result.Status != "unknown" {
		t.Fatal("lost ", told(answer))
	}
	if seen := m.status(made); text(seen.Row.Pending) != "message" || seen.Row.Lifecycle != "running" || seen.Capabilities.Message || seen.Capabilities.Continue {
		t.Fatalf("status %+v pending %s", seen, text(seen.Row.Pending))
	}
	m.codex.finish(t, threadOf(made), "done")
	m.is(made, "create-1", "completed")
	again := m.mutation("task.handoff.message", following(made, "create-1", "correction"), "message-1", "unknown")
	if !again.Accepted {
		t.Fatalf("the repeat %+v", again)
	}
	m.mutation("task.handoff.continue", following(made, "create-1", "next"), "continue-1", "ok")
	m.reached(1, 2, 0, 0, 1)
}

// The proofs are held in memory only. Until the next engine has had Codex checked
// again, a correction it cannot look for stays pending, however its turn ended.
// A check then finds the correction, or shows a Codex that keeps no IDs.
func TestACorrectionIsNotGivenUpBeforeCodexIsCheckedAgain(t *testing.T) {
	t.Parallel()
	for name, keeps := range map[string]bool{
		"found by the next proof": true,
		"never known without it":  false,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := ready(t, control)
			made := m.create("create-1", "goal")
			m.codex.drop("turn/steer")
			lost := m.mutation("task.handoff.message", following(made, "create-1", "correction"), "message-1", "unknown")
			if !lost.Accepted || lost.Receipt.State != "outcome_unknown" {
				t.Fatalf("lost %+v", lost)
			}
			m.codex.finish(t, threadOf(made), "done")
			m.restart("killed")
			m.connect()
			if seen := m.status(made); text(seen.Row.Pending) != "message" || seen.Row.Lifecycle != "running" || seen.Observed {
				t.Fatalf("status %+v pending %s", seen, text(seen.Row.Pending))
			}
			m.disconnect()
			state, code := "known", ""
			if keeps {
				m.selectCodex(m.version)
			} else {
				m.controls, state, code = []string{"interrupt"}, "outcome_unknown", "TASK_OUTCOME_NEVER_KNOWN"
				m.selectCodex(m.version)
				m.routed("killed", time.Hour)
			}
			m.connect()
			m.is(made, "create-1", "completed")
			if stored := m.operation("message-1"); stored.Receipt.State != state || stored.Receipt.Code != code {
				t.Fatalf("operation %+v", stored)
			}
			m.reached(1, 1, 1, 0)
		})
	}
}

// The answer to a continue is lost. Its turn is found by the operation's name and
// it is not started twice.
func TestALostContinueIsFoundAndNeverRepeated(t *testing.T) {
	t.Parallel()
	for how, on := range runs {
		t.Run(how, func(t *testing.T) {
			t.Parallel()
			m := ready(t, control)
			made := m.create("create-1", "goal")
			m.codex.finish(t, threadOf(made), "first answer")
			m.is(made, "create-1", "completed")
			m.codex.drop("turn/start")
			lost := m.mutation("task.handoff.continue", following(made, "create-1", "next"), "continue-1", "unknown")
			if !lost.Accepted || lost.Receipt.State != "outcome_unknown" {
				t.Fatalf("lost %+v", lost)
			}
			on(m)
			m.is(made, "continue-1", "running")
			again := m.mutation("task.handoff.continue", following(made, "create-1", "next"), "continue-1", "ok")
			if text(again.DispatchId) != "continue-1" || again.Receipt.State != "known" {
				t.Fatalf("the repeat %+v", again)
			}
			m.codex.finish(t, threadOf(made), "second answer")
			m.is(made, "continue-1", "completed")
			m.result(made, "continue-1", "second answer")
			m.reached(1, 2, 0, 0, 1)
		})
	}
}

// Close before any observation can settle a lost continue. Both cases leave
// the second turn running on the scripted server.
func TestFreshCloseAfterContinue(t *testing.T) {
	for _, test := range []struct {
		name   string
		status string
		state  string
	}{
		{"reply lost", "unknown", "outcome_unknown"},
		{"reply received", "ok", "known"},
	} {
		t.Run(test.name, func(t *testing.T) {
			m := ready(t, control)
			// Only a fresh launch serves core.fresh.close.
			m.replace("killed")
			made := m.create("create-1", "goal")
			m.codex.finish(t, threadOf(made), "first answer")
			m.is(made, "create-1", "completed")
			if test.status == "unknown" {
				m.codex.drop("turn/start")
			}
			next := m.mutation("task.handoff.continue", following(made, "create-1", "next"), "continue-1", test.status)
			if !next.Accepted || next.Receipt.State != test.state {
				t.Fatalf("continue %+v", next)
			}
			m.reached(1, 2, 0, 0, 1)
			m.chat.ask("computer.member.leave", wire.ComputerMemberLeave{}, "")
			deadline := soon()
			stopped := ok[wire.ComputerConnectorStopped](m.engine.line, "computer.connector.stop", "ComputerConnectorStopped",
				wire.ComputerConnectorStop{
					Kind:           "quit",
					DeadlineMillis: &deadline,
				}, m.next("stop"))
			if stopped.Status != "done" {
				t.Fatal("connector stop ", stopped.Status, " ", text(stopped.Code))
			}
			closed := ok[wire.CoreFreshClosed](m.engine.line, "core.fresh.close", "CoreFreshClosed", wire.CoreFreshClose{}, m.next("close"))
			t.Logf("continue %s, core.fresh.close ok %+v", next.Receipt.State, closed)
			if !closed.Drained {
				t.Fatal("the engine did not drain")
			}
		})
	}
}

// The answer to a stop is lost. While the turn runs it stays unknown; the way the
// turn ends says what can be said, and Codex is asked to stop once.
func TestALostStopIsToldByHowItsTurnEnds(t *testing.T) {
	t.Parallel()
	for how, on := range runs {
		for _, end := range []string{"interrupted", "completed"} {
			t.Run(how+", the turn "+end, func(t *testing.T) {
				t.Parallel()
				m := ready(t, control)
				made := m.create("create-1", "goal")
				m.codex.drop("turn/interrupt")
				if lost := m.stops(made, "create-1", "stop-1", "unknown"); !lost.Requested || lost.Ended || lost.Receipt.State != "outcome_unknown" {
					t.Fatalf("lost %+v", lost)
				}
				on(m)
				if seen := m.observed(made); text(seen.Row.Pending) != "cancel" || seen.Row.Lifecycle != "running" || !seen.Observed {
					t.Fatalf("status %+v pending %s", seen, text(seen.Row.Pending))
				}
				m.stops(made, "create-1", "stop-1", "unknown")
				status := "ok"
				if end == "interrupted" {
					m.codex.interrupt(t, threadOf(made))
				} else {
					m.codex.finish(t, threadOf(made), "done anyway")
					status = "unknown" // Codex may have taken it too late, or never.
				}
				m.is(made, "create-1", end)
				if stopped := m.stops(made, "create-1", "stop-1", status); !stopped.Requested || !stopped.Ended {
					t.Fatalf("stop %+v", stopped)
				}
				m.reached(1, 1, 0, 1)
			})
		}
	}
}

// Two callers that ask one operation at once get one effect. The second is
// answered from what is stored or told that the outcome is not known, never that
// nothing was sent.
func TestOneOperationAskedTwiceAtOnceIsSentOnce(t *testing.T) {
	t.Parallel()
	m := ready(t, control)
	arrived, release := m.codex.hold("turn/start")
	first := m.chat.ask("task.handoff.create", m.creating("goal"), "create-1")
	m.await(arrived, first)
	second := m.chat.ask("task.handoff.create", m.creating("goal"), "create-1")
	release()
	answer := <-first
	if answer == nil || answer.Result == nil || answer.Result.Status != "ok" {
		t.Fatal("the first caller ", told(answer))
	}
	made := read[wire.TaskHandoffMutation](t, "TaskHandoffMutation", *answer.Result)
	again := <-second
	if again == nil || again.Result == nil || again.Result.Status != "ok" && again.Result.Status != "unknown" ||
		again.Result.Data != nil && read[wire.TaskHandoffMutation](t, "TaskHandoffMutation", *again.Result).TaskId != made.TaskId {
		t.Fatal("the second caller ", told(again))
	}
	m.is(made, "create-1", "running")
	m.reached(1, 1, 0, 0)
}
