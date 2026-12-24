//go:build darwin || linux

package handoff_test

import (
	"os"
	"slices"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// The journeys that go wrong in the middle: the engine is killed, Codex leaves,
// hangs or speaks a newer protocol, and two folders work at once.

// found names a task by the operation that created it, for a caller that never
// got an answer to it.
func (m *machine) found(operation string) wire.TaskHandoffMutation {
	m.t.Helper()
	return wire.TaskHandoffMutation{TaskId: m.operation(operation).TaskId}
}

// unseen requires a status that tells what was stored and says that Codex was not
// looked at.
func (m *machine) unseen(at wire.TaskHandoffMutation, dispatch string) wire.TaskHandoffStatus {
	m.t.Helper()
	seen := m.status(at)
	if text(seen.Row.DispatchId) != dispatch || seen.Row.Lifecycle != "running" || seen.Row.Pending != nil || seen.Observed {
		m.t.Fatalf("status %+v pending %s, want a running turn not looked at", seen, text(seen.Row.Pending))
	}
	return seen
}

// notTaken requires a change that Codex did not get.
func (m *machine) notTaken(method string, body any, operation string) {
	m.t.Helper()
	before := m.codex.mutations()
	response := <-m.chat.ask(method, body, operation)
	if response == nil || response.Result == nil || response.Result.Status == "ok" {
		m.t.Fatal(method, " ", told(response))
	}
	m.t.Log(method, " answered ", told(response))
	if got := m.codex.mutations(); got[method] != before[method] || got["turn/steer"] != before["turn/steer"] || got["turn/interrupt"] != before["turn/interrupt"] {
		m.t.Fatal("Codex got ", got, ", before ", before)
	}
}

func TestChatGPTTakesATaskFromStartToResult(t *testing.T) {
	t.Parallel()
	m := ready(t, control)
	made := m.create("create-1", "goal")

	running := m.is(made, "create-1", "running")
	if running.Capabilities != (wire.TaskCapabilities{Message: true, Cancel: true}) || !running.MayNeedApproval {
		t.Fatalf("running %+v", running)
	}
	if early := m.answer(made, "create-1"); early.Lifecycle != "running" || early.Retained || early.Text != "" || !early.Observed {
		t.Fatalf("the result of a running turn %+v", early)
	}
	m.codex.work(t, threadOf(made), m.project+"/main.go")

	sent := m.mutation("task.handoff.message", following(made, "create-1", "correction"), "message-1", "ok")
	if !sent.Accepted || sent.Receipt.State != "known" {
		t.Fatalf("message %+v", sent)
	}
	if turns := m.codex.turns(threadOf(made)); len(turns) != 1 || !slices.Equal(turns[0].inputs, []string{"goal", "correction"}) {
		t.Fatal(turns)
	}
	if stored := m.operation("message-1"); stored.Action != "message" || stored.TaskId != made.TaskId || stored.Receipt.State != "known" {
		t.Fatalf("operation %+v", stored)
	}
	m.is(made, "create-1", "running")

	m.codex.finish(t, threadOf(made), "the answer")
	ended := ok[wire.TaskHandoffStatus](m.chat, "task.handoff.status", "TaskHandoffStatus",
		wire.TaskHandoffStatusRequest{TaskId: made.TaskId, IncludeEvidence: new(true)}, "")
	if ended.Row.Lifecycle != "completed" || !ended.Observed || ended.MayNeedApproval || ended.Capabilities != (wire.TaskCapabilities{Continue: true}) {
		t.Fatalf("ended %+v", ended)
	}
	if text(ended.EvidenceState) != "read" || ended.Evidence == nil || ended.Evidence.CommandCount != 1 || ended.Evidence.FileChangeCount != 1 {
		t.Fatalf("evidence %s %+v", text(ended.EvidenceState), ended.Evidence)
	}
	m.result(made, "create-1", "the answer")
	m.reconnect()
	m.result(made, "create-1", "the answer")
	m.reached(1, 1, 1, 0)
}

// answer is the result read of one dispatch, whatever it says.
func (m *machine) answer(at wire.TaskHandoffMutation, dispatch string) wire.TaskHandoffResult {
	m.t.Helper()
	return ok[wire.TaskHandoffResult](m.chat, "task.handoff.result", "TaskHandoffResult", wire.TaskHandoffResultRequest{TaskId: at.TaskId, DispatchId: dispatch}, "")
}

// The engine is killed at each moment of a turn. The next one tells what it
// knows, and nothing is started twice.
func TestAnEngineKilledAtEachMomentTellsWhatItKnows(t *testing.T) {
	t.Parallel()
	// The thread is made, its answer is not read, and no turn was asked for.
	t.Run("before the turn is asked for", func(t *testing.T) {
		t.Parallel()
		m := ready(t, control)
		arrived, release := m.codex.hold("thread/start")
		m.chat.ask("task.handoff.create", m.creating("goal"), "create-1")
		<-arrived
		m.engine.kill()
		release()
		m.replace("killed")
		made := m.found("create-1")
		if stored := m.operation("create-1"); stored.Receipt.State != "outcome_unknown" {
			t.Fatalf("an operation read looks at nothing: %+v", stored)
		}
		if seen := m.status(made); seen.Row.Lifecycle != "refused" || seen.Row.Pending != nil || !seen.Observed || seen.Capabilities != (wire.TaskCapabilities{}) {
			t.Fatalf("status %+v", seen)
		}
		m.refused("task.handoff.create", m.creating("goal"), "create-1", "TASK_TURN_NOT_STARTED")
		m.reached(1, 0, 0, 0)
		m.create("create-2", "another goal")
		m.reached(2, 1, 0, 0)
	})
	// The request has left, and Codex acts on it only after the next engine looked.
	t.Run("after the turn is asked for", func(t *testing.T) {
		t.Parallel()
		m := ready(t, control)
		arrived, run := m.codex.delay("turn/start")
		m.chat.ask("task.handoff.create", m.creating("goal"), "create-1")
		<-arrived
		m.engine.kill()
		m.replace("killed")
		made := m.found("create-1")
		if seen := m.status(made); text(seen.Row.Pending) != "create" || seen.Observed || seen.Capabilities != (wire.TaskCapabilities{}) {
			t.Fatalf("status %+v", seen)
		}
		if again := m.mutation("task.handoff.create", m.creating("goal"), "create-1", "unknown"); again.TaskId != made.TaskId || again.Receipt.State != "outcome_unknown" {
			t.Fatalf("the repeat %+v", again)
		}
		m.refused("task.handoff.create", m.creating("another"), "create-2", "TASK_PROJECT_BUSY")
		run()
		m.is(made, "create-1", "running")
		m.mutation("task.handoff.create", m.creating("goal"), "create-1", "ok")
		m.reached(1, 1, 0, 0)
	})
	t.Run("while the turn runs", func(t *testing.T) {
		t.Parallel()
		m := ready(t, control)
		made := m.create("create-1", "goal")
		m.engine.kill()
		m.replace("killed")
		seen := m.is(made, "create-1", "running")
		if seen.Capabilities != (wire.TaskCapabilities{Cancel: true}) {
			t.Fatalf("a turn of an earlier engine %+v", seen.Capabilities)
		}
		m.refused("task.handoff.message", following(made, "create-1", "correction"), "message-1", "TASK_STATE_REFUSED")
		m.mutation("task.handoff.create", m.creating("goal"), "create-1", "ok")
		m.codex.finish(t, threadOf(made), "the answer")
		m.is(made, "create-1", "completed")
		m.result(made, "create-1", "the answer")
		m.reached(1, 1, 0, 0)
	})
	// Codex ended the turn, and the engine dies while it reads what was made.
	t.Run("before the result is stored", func(t *testing.T) {
		t.Parallel()
		m := ready(t, control)
		made := m.create("create-1", "goal")
		m.codex.finish(t, threadOf(made), "the answer")
		arrived, release := m.codex.hold("thread/items/list")
		m.chat.ask("task.handoff.status", wire.TaskHandoffStatusRequest{TaskId: made.TaskId}, "")
		<-arrived
		m.engine.kill()
		release()
		m.replace("killed")
		if stored := m.operation("create-1"); text(stored.Receipt.Lifecycle) != "running" || stored.Receipt.Result != "" {
			t.Fatalf("nothing of the end was stored: %+v", stored)
		}
		m.is(made, "create-1", "completed")
		m.result(made, "create-1", "the answer")
		m.reached(1, 1, 0, 0)
	})
}

// Codex leaves while a turn runs and comes back with what it had.
func TestCodexThatLeavesAndReturnsKeepsTheTask(t *testing.T) {
	t.Parallel()
	t.Run("asked while it is gone", func(t *testing.T) {
		t.Parallel()
		m := ready(t, control)
		made := m.create("create-1", "goal")
		m.codex.exit()
		m.unseen(made, "create-1")
		if got := m.answer(made, "create-1"); got.Lifecycle != "running" || got.Retained || got.Observed {
			t.Fatalf("result %+v", got)
		}
		m.notTaken("task.handoff.message", following(made, "create-1", "lost"), "message-1")
		m.codex.listen(t)
		m.is(made, "create-1", "running")
		m.mutation("task.handoff.message", following(made, "create-1", "correction"), "message-2", "ok")
		m.codex.finish(t, threadOf(made), "the answer")
		m.is(made, "create-1", "completed")
		m.result(made, "create-1", "the answer")
		m.reached(1, 1, 1, 0)
	})
	// Nothing was asked of it while it was gone, and the engine still holds the
	// connection that ended with it.
	t.Run("restarted between two calls", func(t *testing.T) {
		t.Parallel()
		m := ready(t, control)
		made := m.create("create-1", "goal")
		m.codex.exit()
		m.codex.listen(t)
		m.is(made, "create-1", "running")
		m.mutation("task.handoff.message", following(made, "create-1", "correction"), "message-1", "ok")
		m.codex.exit()
		m.codex.listen(t)
		if stopped := m.stops(made, "create-1", "stop-1", "ok"); !stopped.Requested || stopped.Receipt.State != "known" {
			t.Fatalf("stop %+v", stopped)
		}
		m.codex.interrupt(t, threadOf(made))
		m.is(made, "create-1", "interrupted")
		m.reached(1, 1, 1, 1)
	})
	t.Run("stopped while it is gone", func(t *testing.T) {
		t.Parallel()
		m := ready(t, control)
		made := m.create("create-1", "goal")
		m.codex.exit()
		m.notTaken("task.handoff.stop", stopping(made, "create-1"), "stop-1")
		if seen := m.unseen(made, "create-1"); seen.Row.CancelRequested {
			t.Fatalf("a stop Codex never got is told as taken: %+v", seen)
		}
		m.codex.listen(t)
		if stopped := m.stops(made, "create-1", "stop-2", "ok"); stopped.Receipt.State != "known" {
			t.Fatalf("stop %+v", stopped)
		}
		m.codex.interrupt(t, threadOf(made))
		m.is(made, "create-1", "interrupted")
		m.reached(1, 1, 0, 1)
	})
}

// Codex answers nothing for a while. A status still says what is stored.
func TestACodexThatHangsLeavesTheTaskAsStored(t *testing.T) {
	t.Parallel()
	m := ready(t, control)
	made := m.create("create-1", "goal")
	resume := m.codex.hang()
	m.unseen(made, "create-1")
	m.notTaken("task.handoff.message", following(made, "create-1", "into the hang"), "message-1")
	resume()
	m.is(made, "create-1", "running")
	m.mutation("task.handoff.message", following(made, "create-1", "correction"), "message-2", "ok")
	m.codex.finish(t, threadOf(made), "the answer")
	m.is(made, "create-1", "completed")
	m.result(made, "create-1", "the answer")
	m.reached(1, 1, 1, 0)
}

func TestACodexWithANewerProtocolIsNotGuessedAt(t *testing.T) {
	t.Parallel()
	t.Run("new notices, requests and fields", func(t *testing.T) {
		t.Parallel()
		m := ready(t, control)
		for _, method := range []string{"thread/read", "thread/turns/list", "thread/items/list", "turn/start", "turn/steer"} {
			m.codex.newer(method, func(result map[string]any) { result["addedLater"] = map[string]any{"deep": true} })
		}
		made := m.create("create-1", "goal")
		m.codex.broadcast(map[string]any{"method": "thread/addedLater", "params": map[string]any{"threadId": threadOf(made)}})
		if sent := m.codex.broadcast(map[string]any{"id": "added-later", "method": "item/addedLater/ask", "params": map[string]any{}}); sent != 1 {
			t.Fatal("the request reached ", sent, " clients")
		}
		m.mutation("task.handoff.message", following(made, "create-1", "correction"), "message-1", "ok")
		m.is(made, "create-1", "running")
		m.codex.finish(t, threadOf(made), "the answer")
		m.is(made, "create-1", "completed")
		m.result(made, "create-1", "the answer")
		if refused := m.codex.answered(); refused != 1 {
			t.Fatal("the unknown request was answered ", refused, " times")
		}
		m.reached(1, 1, 1, 0)
	})
	t.Run("a turn state it does not know", func(t *testing.T) {
		t.Parallel()
		m := ready(t, control)
		made := m.create("create-1", "goal")
		m.codex.newer("thread/turns/list", func(result map[string]any) {
			for _, row := range result["data"].([]any) {
				row.(map[string]any)["status"] = "paused"
			}
		})
		m.unseen(made, "create-1")
		m.notTaken("task.handoff.message", following(made, "create-1", "into the pause"), "message-1")
		m.codex.newer("thread/turns/list", nil)
		m.codex.finish(t, threadOf(made), "the answer")
		m.is(made, "create-1", "completed")
		m.result(made, "create-1", "the answer")
		m.reached(1, 1, 0, 0)
	})
	t.Run("a start answered in another shape", func(t *testing.T) {
		t.Parallel()
		m := ready(t, control)
		m.codex.newer("turn/start", func(result map[string]any) {
			result["turnRef"] = result["turn"]
			delete(result, "turn")
		})
		made := m.mutation("task.handoff.create", m.creating("goal"), "create-1", "unknown")
		m.is(made, "create-1", "running")
		again := m.mutation("task.handoff.create", m.creating("goal"), "create-1", "ok")
		m.codex.finish(t, threadOf(again), "the answer")
		m.is(made, "create-1", "completed")
		m.reached(1, 1, 0, 0)
	})
}

// place is one folder of the owner's and the project the route names it with.
type place struct{ folder, project, projectID string }

// another approves a second folder, of another project, and routes Codex there.
// It gives back the first one.
func (m *machine) another() (first place) {
	m.t.Helper()
	first = place{m.folder, m.project, m.projectID}
	m.disconnect()
	m.project, m.projectID = m.at("second"), "22222222-2222-4222-8222-222222222222"
	for _, name := range []string{"second/.git/objects", "second/.git/refs/heads"} {
		must(m.t, os.MkdirAll(m.at(name), 0700))
	}
	must(m.t, os.WriteFile(m.at("second/.git/HEAD"), []byte("ref: refs/heads/main\n"), 0600))
	must(m.t, os.WriteFile(m.at("second/.git/refs/heads/main"), []byte(revision+"\n"), 0600))
	m.codex.add(m.projectID, m.project)
	m.addFolder("Second", "add-second")
	m.route(time.Hour)
	m.connect()
	return first
}

// turnTo routes Codex back to a folder that is approved, and gives back the one
// it was routed to.
func (m *machine) turnTo(to place) (from place) {
	m.t.Helper()
	from = place{m.folder, m.project, m.projectID}
	m.disconnect()
	m.folder, m.project, m.projectID = to.folder, to.project, to.projectID
	m.route(time.Hour)
	m.connect()
	return from
}

// Two workers, each in its own folder. The stop of one ends that one alone.
func TestTwoFoldersWorkAtOnceAndOneIsStopped(t *testing.T) {
	t.Parallel()
	m := ready(t, control)
	here := m.create("create-1", "goal here")
	first := m.another()
	there := m.create("create-2", "goal there")
	if threadOf(here) == threadOf(there) || here.TaskId == there.TaskId {
		t.Fatalf("one task in two folders: %+v %+v", here, there)
	}
	m.reached(2, 2, 0, 0)
	if stopped := m.stops(there, "create-2", "stop-2", "ok"); stopped.Receipt.State != "known" {
		t.Fatalf("stop %+v", stopped)
	}
	m.codex.interrupt(t, threadOf(there))
	m.is(there, "create-2", "interrupted")
	if turns := m.codex.turns(threadOf(here)); len(turns) != 1 || turns[0].status != "inProgress" {
		t.Fatal("the other worker was touched ", turns)
	}

	second := m.turnTo(first)
	m.refused("task.handoff.status", wire.TaskHandoffStatusRequest{TaskId: there.TaskId}, "", "TASK_NOT_FOUND")
	if seen := m.is(here, "create-1", "running"); seen.Row.CancelRequested {
		t.Fatalf("status %+v", seen)
	}
	m.codex.finish(t, threadOf(here), "the answer here")
	m.is(here, "create-1", "completed")
	m.result(here, "create-1", "the answer here")
	m.turnTo(second)
	m.is(there, "create-2", "interrupted")
	m.reached(2, 2, 0, 1)
}
