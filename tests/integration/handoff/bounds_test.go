//go:build darwin || linux

package handoff_test

import (
	"strings"
	"testing"
	"time"
)

// The journeys of turns that hold more than the client of Codex reads.

// A turn whose final text cannot be read has ended all the same: the task is told
// completed without it, and its folder takes the next task.
func TestATurnWithoutAReadableTextEndsAndFreesTheFolder(t *testing.T) {
	t.Parallel()
	for name, bytes := range map[string]int{
		"over the result bound":              64<<10 + 1,
		"in a page over the transport bound": 9 << 20,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := ready(t, control)
			made := m.create("create-1", "goal")
			m.codex.finish(t, threadOf(made), strings.Repeat("x", bytes))
			m.is(made, "create-1", "completed")
			m.unread(made, "create-1")
			next := m.create("create-2", "more")
			m.codex.finish(t, threadOf(next), "done")
			m.is(next, "create-2", "completed")
			m.result(next, "create-2", "done")
			m.reached(2, 2, 0, 0)
		})
	}
}

// A lost correction that the client does not find within its bound is never known
// once the turn has ended, and the task goes on.
func TestALostCorrectionInATurnLongerThanTheBoundIsNeverKnown(t *testing.T) {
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
	m.codex.grow(t, threadOf(made), 3200)
	m.codex.finish(t, threadOf(made), "done")
	// A status read can spend its budget searching for the correction and
	// leave the final answer for the next read. Only repeat the observation.
	before := m.codex.pages()
	deadline := time.Now().Add(patience)
	for {
		seen := m.status(made)
		if text(seen.Row.DispatchId) == "create-1" && seen.Row.Lifecycle == "running" && time.Now().Before(deadline) {
			continue
		}
		if text(seen.Row.DispatchId) != "create-1" || seen.Row.Lifecycle != "completed" || seen.Row.Pending != nil || !seen.Observed {
			t.Fatalf("waiting for completion after %d pages: %+v", m.codex.pages()-before, seen)
		}
		break
	}
	if stored := m.operation("message-1"); stored.Receipt.State != "outcome_unknown" || stored.Receipt.Code != "TASK_OUTCOME_NEVER_KNOWN" {
		t.Fatalf("operation %+v", stored)
	}
	m.mutation("task.handoff.continue", following(made, "create-1", "next"), "continue-1", "ok")
	m.reached(1, 2, 0, 0, 1)
}

// A correction that Codex never took is never known also where the page after it
// is too large for the transport: no look reads past that page.
func TestALostCorrectionBeforeAnUnreadableAnswerIsNeverKnown(t *testing.T) {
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
	m.codex.grow(t, threadOf(made), 10)
	m.codex.finish(t, threadOf(made), strings.Repeat("x", 9<<20))
	m.is(made, "create-1", "completed")
	if stored := m.operation("message-1"); stored.Receipt.State != "outcome_unknown" || stored.Receipt.Code != "TASK_OUTCOME_NEVER_KNOWN" {
		t.Fatalf("operation %+v", stored)
	}
	m.mutation("task.handoff.continue", following(made, "create-1", "next"), "continue-1", "ok")
	m.reached(1, 2, 0, 0, 1)
}

// A lost correction is searched for also beside a final answer that is too large
// to be read, on a later page of the same turn.
func TestALostCorrectionBesideAnUnreadableAnswerIsFound(t *testing.T) {
	t.Parallel()
	m := ready(t, control)
	made := m.create("create-1", "goal")
	m.codex.drop("turn/steer")
	if lost := m.mutation("task.handoff.message", following(made, "create-1", "correction"), "message-1", "unknown"); !lost.Accepted {
		t.Fatalf("lost %+v", lost)
	}
	m.codex.grow(t, threadOf(made), 10)
	m.codex.finish(t, threadOf(made), strings.Repeat("x", 9<<20))
	m.is(made, "create-1", "completed")
	if stored := m.operation("message-1"); stored.Receipt.State != "known" {
		t.Fatalf("operation %+v", stored)
	}
	m.reached(1, 1, 1, 0)
}
