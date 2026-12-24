//go:build darwin || linux

package handoff_test

import (
	"slices"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// The journeys where an answer is lost on a change of a running task, where one
// operation is asked twice at once, and where Codex is not proven.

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
	<-arrived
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
	m.reached(1, 2, 0, 0)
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
			m.reached(1, 2, 0, 0)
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
				if seen := m.status(made); text(seen.Row.Pending) != "cancel" || seen.Row.Lifecycle != "running" || !seen.Observed {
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
	<-arrived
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

// A Codex whose schema does not prove a further control has the action that needs
// it refused by name, and keeps the rest.
func TestAnUnprovenCodexHasWhatItCannotProveRefused(t *testing.T) {
	t.Parallel()
	m := ready(t, control)
	m.disconnect()
	m.controls = nil
	m.selectCodex(m.version)
	m.connect()
	m.refused("task.handoff.create", m.creating("goal"), "create-0", "TASK_CAPABILITY_UNAVAILABLE")
	m.reached(0, 0, 0, 0)

	m.disconnect()
	m.controls = []string{"message"}
	m.selectCodex(m.version)
	m.connect()
	made := m.create("create-1", "goal")
	m.refused("task.handoff.stop", stopping(made, "create-1"), "stop-1", "TASK_CAPABILITY_UNAVAILABLE")
	m.mutation("task.handoff.message", following(made, "create-1", "correction"), "message-1", "ok")
	m.reached(1, 1, 1, 0)
}

// The proofs are saved nowhere. After a restart the task is followed, and nothing
// that needs a proof changes it until the desktop checked Codex again.
func TestAfterARestartAProofIsMeasuredAgain(t *testing.T) {
	t.Parallel()
	m := ready(t, control)
	made := m.create("create-1", "goal")
	m.restart("killed")
	m.connect()
	seen := m.is(made, "create-1", "running")
	if seen.Capabilities.Cancel || seen.Capabilities.Continue {
		t.Fatalf("capabilities %+v", seen.Capabilities)
	}
	m.refused("task.handoff.stop", stopping(made, "create-1"), "stop-1", "TASK_CAPABILITY_UNAVAILABLE")
	m.disconnect()
	m.selectCodex(m.version)
	m.connect()
	if stopped := m.stops(made, "create-1", "stop-2", "ok"); stopped.Receipt.State != "known" {
		t.Fatalf("stop %+v", stopped)
	}
	m.reached(1, 1, 0, 1)
}

// A status with evidence reports the work of a turn that was seen to end, and none
// of a turn that runs.
func TestAStatusReportsTheWorkOfAnEndedTurn(t *testing.T) {
	t.Parallel()
	m := ready(t, control)
	made := m.create("create-1", "goal")
	asked := wire.TaskHandoffStatusRequest{TaskId: made.TaskId, IncludeEvidence: new(true)}
	evidence := func() wire.TaskHandoffStatus {
		return ok[wire.TaskHandoffStatus](m.chat, "task.handoff.status", "TaskHandoffStatus", asked, "")
	}
	m.codex.work(t, threadOf(made), m.project+"/notes.md")
	if seen := evidence(); text(seen.EvidenceState) != "turn_not_seen_ended" || seen.Evidence != nil {
		t.Fatalf("running %+v", seen)
	}
	m.codex.finish(t, threadOf(made), "done")
	seen := evidence()
	if text(seen.EvidenceState) != "read" || seen.Evidence == nil {
		t.Fatalf("ended %+v %s", seen, text(seen.EvidenceState))
	}
	got := *seen.Evidence
	paths := []string{}
	for _, named := range got.ReportedPaths {
		paths = append(paths, named.Path)
	}
	if got.CommandCount != 1 || got.FileChangeCount != 1 || got.FailedFileChangeCount != 0 || len(got.ReportedCommands) != 1 ||
		got.ReportedCommands[0].ReportedExitCode == nil || *got.ReportedCommands[0].ReportedExitCode != 0 || !slices.Equal(paths, []string{"notes.md"}) {
		t.Fatalf("evidence %+v", got)
	}
}
