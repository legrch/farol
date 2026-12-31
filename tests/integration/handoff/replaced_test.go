//go:build darwin || linux

package handoff_test

import (
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// Codex's shared server is replaced by its own update and by a restart, and can
// be stopped. Farol goes on over whichever listens at the socket's path, and what
// it has stored is read over none.

// stored reads the journal, which asks no server.
func (m *machine) stored(made wire.TaskHandoffMutation) {
	m.t.Helper()
	rows := ok[wire.TaskHandoffList](m.chat, "task.handoff.list", "TaskHandoffList", wire.TaskHandoffListRequest{}, "").Rows
	if len(rows) != 1 || rows[0].TaskId != made.TaskId || m.operation("create-1").TaskId != made.TaskId {
		m.t.Fatalf("list %+v", rows)
	}
	m.status(made)
}

// The server is replaced before the first byte of an effect: the old connection
// still stands, and nothing is written on it.
func TestAServerReplacedBeforeAnEffectGetsNothing(t *testing.T) {
	t.Parallel()
	m := ready(t, control)
	arrived, release := m.codex.hold("model/list")
	defer release()
	asked := m.chat.ask("task.handoff.create", m.creating("goal"), "create-1")
	m.await(arrived, asked)
	m.codex.replace(t, m.socket)
	release()
	answer := <-asked
	if answer == nil || answer.Result == nil || answer.Result.Status == "ok" || answer.Result.Status == "unknown" {
		t.Fatal("the create ", told(answer))
	}
	m.reached(0, 0, 0, 0)
	made := m.create("create-1", "goal")
	m.stored(made)
	m.reached(1, 1, 0, 0)
}

// The server is replaced after the first byte: one mutation at most, and what
// became of it is unknown.
func TestAServerReplacedDuringAnEffectRepeatsNothing(t *testing.T) {
	t.Parallel()
	m := ready(t, control)
	made := m.create("create-1", "goal")
	arrived, release := m.codex.hold("turn/steer")
	defer release()
	body := following(made, "create-1", "correction")
	asked := m.chat.ask("task.handoff.message", body, "message-1")
	m.await(arrived, asked)
	old := m.codex.peers()
	m.codex.leave(t, m.socket)
	m.codex.disconnect()
	release()
	answer := <-asked
	if answer == nil || answer.Result == nil || answer.Result.Status != "unknown" {
		t.Fatal("the message ", told(answer))
	}
	m.stored(made)
	m.codex.listen(t, m.socket)
	m.chat.call("task.handoff.message", body, "message-1")
	m.stored(made)
	if !m.observed(made).Observed || !m.codex.left(old) {
		t.Fatal("no read of the server that listens now")
	}
	m.reached(1, 1, 1, 0)
}

// The server is replaced between the thread and the turn of a create.
func TestAServerReplacedBetweenTheThreadAndTheTurnStartsNoWorker(t *testing.T) {
	t.Parallel()
	m := ready(t, control)
	arrived, release := m.codex.hold("thread/start")
	defer release()
	asked := m.chat.ask("task.handoff.create", m.creating("goal"), "create-1")
	m.await(arrived, asked)
	m.codex.replace(t, m.socket)
	release()
	answer := <-asked
	if answer == nil || answer.Result == nil || answer.Result.Status != "unknown" {
		t.Fatal("the create ", told(answer))
	}
	if stored := m.operation("create-1"); !stored.Accepted {
		t.Fatalf("operation %+v", stored)
	}
	m.reached(1, 0, 0, 0)
	m.create("create-2", "another goal")
	m.reached(2, 1, 0, 0)
}

// The server is replaced while a read runs, and the next one succeeds.
func TestAReadGoesOnOverTheReplacedServer(t *testing.T) {
	t.Parallel()
	m := ready(t, control)
	made := m.create("create-1", "goal")
	if !m.observed(made).Observed {
		t.Fatal("not observed before")
	}
	arrived, release := m.codex.hold("thread/turns/list")
	defer release()
	asked := m.chat.ask("task.handoff.status", wire.TaskHandoffStatusRequest{TaskId: made.TaskId}, "")
	m.await(arrived, asked)
	m.codex.replace(t, m.socket)
	m.codex.disconnect()
	release()
	if answer := <-asked; answer == nil || answer.Result == nil || answer.Result.Status != "ok" {
		t.Fatal("the read ", told(answer))
	}
	m.stored(made)
	if !m.observed(made).Observed {
		t.Fatal("the next read saw nothing")
	}
	m.reached(1, 1, 0, 0)
}

// The server is replaced while nothing runs: the next operation gets a grant and
// a client of the new one, and the old clients are closed.
func TestTheNextOperationTakesTheReplacedServer(t *testing.T) {
	t.Parallel()
	m := ready(t, control)
	made := m.create("create-1", "goal")
	if !m.observed(made).Observed {
		t.Fatal("not observed before")
	}
	old := m.codex.peers()
	if len(old) == 0 {
		t.Fatal("no client to replace")
	}
	m.codex.replace(t, m.socket)
	m.mutation("task.handoff.message", following(made, "create-1", "correction"), "message-1", "ok")
	if !m.observed(made).Observed {
		t.Fatal("the read saw nothing")
	}
	for deadline := time.Now().Add(5 * time.Second); !m.codex.left(old); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("a client of the former server stays open")
		}
	}
	m.stored(made)
	m.reached(1, 1, 1, 0)
}

// Without a server nothing is asked of Codex and stored work is read; once one
// listens, the next grant works.
func TestTheNextGrantWorksOnceAServerAppears(t *testing.T) {
	t.Parallel()
	m := ready(t, control)
	made := m.create("create-1", "goal")
	m.codex.finish(t, threadOf(made), "saved answer")
	m.is(made, "create-1", "completed")
	m.codex.leave(t, m.socket)
	m.codex.disconnect()
	m.stored(made)
	m.result(made, "create-1", "saved answer")
	if outcome := m.chat.call("task.handoff.create", m.creating("another"), "create-2"); outcome.Status == "ok" || outcome.Status == "unknown" {
		t.Fatal("a create without a server ", outcome.Status, " ", text(outcome.Code))
	}
	m.reached(1, 1, 0, 0)
	m.codex.listen(t, m.socket)
	m.create("create-2", "another")
	m.result(made, "create-1", "saved answer")
	m.reached(2, 2, 0, 0)
}
