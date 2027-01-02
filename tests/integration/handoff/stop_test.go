//go:build darwin || linux

package handoff_test

import (
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// The owner stops the connector while Codex is slow to answer a change. The Stop is
// confirmed in its own time, the change stays unknown, and a status over the next
// connector finds what Codex made of it once it did. Codex is asked once.
func TestAStopDoesNotWaitForCodex(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]struct {
		vendor string
		body   func(*machine, wire.TaskHandoffMutation) any
		// dispatch is the turn that runs once Codex has answered.
		dispatch    string
		threads     int
		turns       int
		corrections int
		stopped     int
	}{
		"create": {"turn/start", func(m *machine, _ wire.TaskHandoffMutation) any { return m.creating("goal") }, "effect", 1, 1, 0, 0},
		"message": {"turn/steer", func(_ *machine, at wire.TaskHandoffMutation) any {
			return following(at, "create-1", "correction")
		}, "create-1", 1, 1, 1, 0},
		"continue": {"turn/start", func(_ *machine, at wire.TaskHandoffMutation) any {
			return following(at, "create-1", "next")
		}, "effect", 1, 2, 0, 0},
		"stop": {"turn/interrupt", func(_ *machine, at wire.TaskHandoffMutation) any {
			return stopping(at, "create-1")
		}, "create-1", 1, 1, 0, 1},
	} {
		// The first is inside what a change gives Codex, the second is past it.
		for _, slow := range []time.Duration{8 * time.Second, 25 * time.Second} {
			t.Run(name+", answered after "+slow.String(), func(t *testing.T) {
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
				arrived, run := m.codex.delay(change.vendor)
				call := m.chat.ask("task.handoff."+name, change.body(m, made), "effect")
				m.await(arrived, call)
				answers := time.After(slow)

				watching := m.chat.ask("computer.member.observe", wire.Empty{}, "")
				ending := m.engine.ask("computer.connector.stop", wire.ComputerConnectorStop{Kind: "owner"}, m.next("stop"))
				if heard := <-watching; heard == nil || heard.Result == nil || !read[wire.ComputerMemberState](t, "ComputerMemberState", *heard.Result).Stopping {
					t.Fatal("the MCP process was not told to leave: ", told(heard))
				}
				if last := <-call; last == nil || last.Result == nil || last.Result.Status != "unknown" {
					t.Fatal("the change ", told(last))
				}
				m.chat.call("computer.member.leave", wire.ComputerMemberLeave{}, "")
				if answer := <-ending; answer == nil || answer.Result == nil || answer.Result.Status != "ok" {
					t.Fatal("the Stop ", told(answer))
				} else if stopped := read[wire.ComputerConnectorStopped](t, "ComputerConnectorStopped", *answer.Result); stopped.Status != "done" {
					t.Fatal("the Stop ", stopped.Status, " ", text(stopped.Code))
				}

				m.connect()
				stored := m.operation("effect")
				if !stored.Accepted || stored.Receipt.State != "outcome_unknown" {
					t.Fatalf("operation %+v", stored)
				}
				made.TaskId = stored.TaskId
				if seen := m.status(made); text(seen.Row.Pending) != stored.Action {
					t.Fatalf("status before the answer %+v pending %s", seen, text(seen.Row.Pending))
				}
				<-answers
				run()
				if name == "stop" {
					m.codex.interrupt(t, threadOf(made))
					m.is(made, change.dispatch, "interrupted")
				} else {
					m.is(made, change.dispatch, "running")
				}
				if stored := m.operation("effect"); stored.Receipt.State != "known" {
					t.Fatalf("operation %+v", stored)
				}
				if again := m.chat.call("task.handoff."+name, change.body(m, made), "effect"); again.Status != "ok" {
					t.Fatal("the repeat ", again.Status, " ", text(again.Code))
				}
				m.reached(change.threads, change.turns, change.corrections, change.stopped, change.turns-change.threads)
			})
		}
	}
}
