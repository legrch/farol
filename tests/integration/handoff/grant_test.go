//go:build darwin || linux

package handoff_test

import (
	"os"
	"slices"
	"strconv"
	"syscall"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// withdraw asks for a change and takes write access from the folder, which ends the
// route, once Codex holds the answer to vendor. The MCP process hears that its
// connector stops and leaves with its last answer, which is given back. Codex
// answers after that.
func (m *machine) withdraw(vendor, method string, body any, operation string) *wire.Response {
	m.t.Helper()
	arrived, release := m.codex.hold(vendor)
	defer release()
	call := m.chat.ask(method, body, operation)
	m.await(arrived, call)
	watching := m.chat.ask("computer.member.observe", wire.Empty{}, "")
	changing := m.engine.ask("computer.authority.change", asked("computer.update-access", "access", map[string]any{
		"workspaceId": m.folder,
		"access":      "read",
	}), m.next("change"))
	if heard := <-watching; heard == nil || heard.Result == nil || !read[wire.ComputerMemberState](m.t, "ComputerMemberState", *heard.Result).Stopping {
		m.t.Fatal("the MCP process was not told to leave: ", told(heard))
	}
	last := <-call
	if last == nil || last.Result == nil {
		m.t.Fatal(method, " ", told(last))
	}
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
	m.decide("computer.update-access", "access", map[string]any{
		"workspaceId": m.folder,
		"access":      "write",
	})
	m.route(time.Hour)
	m.connect()
}

// The route goes before the turn is asked for, so there is no worker and there will
// be none under the withdrawn approval.
func TestARouteWithdrawnBeforeTheTurnStartsNoWorker(t *testing.T) {
	t.Parallel()
	for name, moment := range map[string]struct {
		vendor  string
		last    string
		repeat  string
		threads int
	}{
		// Codex was only looked at: nothing was sent or stored, and the repeat is the
		// first request of its name.
		"while Codex is qualified": {"model/list", "unavailable", "ok", 0},
		// The thread is there and Farol did not hear of it, so it asked for no turn.
		"between the thread and the turn": {"thread/start", "unknown", "unknown", 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := ready(t, control)
			if last := m.withdraw(moment.vendor, "task.handoff.create", m.creating("goal"), "create-1"); last.Result.Status != moment.last {
				t.Fatal("the create ", told(last))
			}
			m.reached(moment.threads, 0, 0, 0)
			m.restore()
			again := m.chat.call("task.handoff.create", m.creating("goal"), "create-1")
			// The collector may already have established that no turn started.
			settled := again.Status == "refused" && text(again.Code) == "TASK_TURN_NOT_STARTED"
			if again.Status != moment.repeat && !(moment.repeat == "unknown" && settled) {
				t.Fatal("the repeat ", again.Status, " ", text(again.Code), " ", string(again.Data))
			}
			if moment.repeat == "unknown" {
				m.create("create-2", "another goal") // It settles the first, so the folder is free.
				if stored := m.operation("create-1"); stored.Receipt.State != "refused" || stored.Receipt.Code != "TASK_TURN_NOT_STARTED" {
					t.Fatalf("operation %+v", stored)
				}
			}
			m.reached(moment.threads+1, 1, 0, 0)
		})
	}
}

// The route goes while Codex holds the answer to an effect it took. The effect is
// never told as refused, and it is not made again under the next route.
func TestARouteWithdrawnDuringAnEffectRepeatsNothing(t *testing.T) {
	t.Parallel()
	for name, effect := range map[string]struct {
		method      string
		vendor      string
		body        func(*machine, wire.TaskHandoffMutation) any
		threads     int
		turns       int
		corrections int
		stopped     int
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
			if last := m.withdraw(effect.vendor, effect.method, effect.body(m, made), "effect"); last.Result.Status != "unknown" {
				t.Fatal("the change ", told(last))
			}
			m.reached(effect.threads, effect.turns, effect.corrections, effect.stopped, effect.turns-effect.threads)
			m.restore()
			again := m.chat.call(effect.method, effect.body(m, made), "effect")
			if again.Status != "ok" && again.Status != "unknown" {
				t.Fatal("an effect that Codex took is told as ", again.Status, " ", text(again.Code))
			}
			if stored := m.operation("effect"); !stored.Accepted || stored.Receipt.State != "known" && stored.Receipt.State != "outcome_unknown" {
				t.Fatalf("operation %+v", stored)
			}
			m.reached(effect.threads, effect.turns, effect.corrections, effect.stopped, effect.turns-effect.threads)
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

// Another project is another binding: the stored task of the first one is told
// wherever its folder may be read. Without the saved route of its binding, and
// without a Codex for its project, nothing of it is changed.
func TestAnotherProjectChangesNothingOfTheTask(t *testing.T) {
	t.Parallel()
	m := ready(t, control)
	made := m.create("create-1", "goal")
	m.unshare() // Only the saved route reaches a Codex from here.
	first := m.projectID
	switchTo := func(project string) {
		m.disconnect()
		m.projectID = project
		m.codex.move(project)
		m.route(time.Hour)
		m.connect()
	}
	switchTo("22222222-2222-4222-8222-222222222222")
	rows := ok[wire.TaskHandoffList](m.chat, "task.handoff.list", "TaskHandoffList", wire.TaskHandoffListRequest{}, "").Rows
	if len(rows) != 1 || rows[0].TaskId != made.TaskId || text(rows[0].DispatchId) != "create-1" || rows[0].Lifecycle != "running" {
		t.Fatalf("list %+v", rows)
	}
	if seen := m.status(made); seen.Row.TaskId != made.TaskId || seen.Row.Lifecycle != "running" || seen.Observed || seen.Capabilities != (wire.TaskCapabilities{}) {
		t.Fatalf("status %+v", seen)
	}
	got := ok[wire.TaskHandoffResult](m.chat, "task.handoff.result", "TaskHandoffResult", wire.TaskHandoffResultRequest{
		TaskId:     made.TaskId,
		DispatchId: "create-1",
	}, "")
	if got.TaskId != made.TaskId || got.Lifecycle != "running" || got.Retained || got.Observed || got.Text != "" {
		t.Fatalf("result %+v", got)
	}
	if stored := m.operation("create-1"); stored.TaskId != made.TaskId {
		t.Fatalf("operation %+v", stored)
	}
	m.refused("task.handoff.message", following(made, "create-1", "correction"), "message-1", "CODEX_DAEMON_UNAVAILABLE")
	m.refused("task.handoff.stop", stopping(made, "create-1"), "stop-1", "CODEX_DAEMON_UNAVAILABLE")
	switchTo(first)
	m.is(made, "create-1", "running")
	m.reached(1, 1, 0, 0)
}

// Another choice of Codex ends the route: the stored row is all that is told,
// and the owner's next approval gives the task back.
func TestAnotherHostGenerationNeedsAnotherApproval(t *testing.T) {
	t.Parallel()
	m := ready(t, control)
	made := m.create("create-1", "goal")
	m.unshare() // Only the saved route reaches a Codex from here.
	m.disconnect()
	m.selectCodex("1.2.4")
	m.connect()
	if seen := m.status(made); seen.Row.TaskId != made.TaskId || seen.Row.Lifecycle != "running" || seen.Observed || seen.Capabilities != (wire.TaskCapabilities{}) {
		t.Fatalf("status %+v", seen)
	}
	m.refused("task.handoff.stop", stopping(made, "create-1"), "stop-1", "CODEX_DAEMON_UNAVAILABLE")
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
	m.unshare() // Only the saved route reaches a Codex from here.
	m.rights = "see"
	m.replace("retired")
	if seen := m.status(made); seen.Row.Lifecycle != "running" || seen.Observed || seen.Capabilities != (wire.TaskCapabilities{}) {
		t.Fatalf("journal status %+v", seen)
	}
	for method, body := range map[string]any{
		"create":   m.creating("another"),
		"message":  following(made, "create-1", "correction"),
		"continue": following(made, "create-1", "next"),
		"stop":     stopping(made, "create-1"),
	} {
		if outcome := m.chat.call("task.handoff."+method, body, method); outcome.Status == "ok" || outcome.Status == "unknown" {
			t.Error(method, " ", outcome.Status, " ", text(outcome.Code))
		}
	}
	m.reached(1, 1, 0, 0)
}

// removeFolder removes the folder itself, the real end of the right to read what is
// stored of it: the answer is refused and the list leaves the row out. Another
// folder is added first, so that an approval with a folder is left.
func (m *machine) removeFolder(made wire.TaskHandoffMutation, dispatch string) {
	m.t.Helper()
	m.disconnect()
	root, label, access := m.at("elsewhere"), "Elsewhere", "read"
	must(m.t, os.Mkdir(root, 0o700))
	info, err := os.Lstat(root)
	must(m.t, err)
	stat := info.Sys().(*syscall.Stat_t)
	added := ok[wire.ComputerAuthorityChanged](m.engine.line, "computer.authority.change", "ComputerAuthorityChanged",
		wire.ComputerAuthorityChange{
			Command: `{"kind":"computer.add-workspace","access":"` + access + `"}`,
			Add: &wire.ComputerAuthorityAdd{Access: &access,
				Picked: &wire.FolderPicked{
					Answer: "chosen",
					Root:   &root,
					Label:  &label,
					Identity: &wire.FolderRootIdentity{
						Device: strconv.FormatUint(uint64(stat.Dev), 10),
						Inode:  strconv.FormatUint(stat.Ino, 10),
					},
				}},
		}, m.next("add-folder"))
	if added.Status != "done" {
		m.t.Fatal("the other folder ", added.Status, " ", text(added.Code))
	}
	m.decide("computer.remove-workspace", "remove", map[string]any{"workspaceId": m.folder})
	m.connect()
	m.refused("task.handoff.result", wire.TaskHandoffResultRequest{
		TaskId:     made.TaskId,
		DispatchId: dispatch,
	}, "", "TASK_NOT_FOUND")
	rows := ok[wire.TaskHandoffList](m.chat, "task.handoff.list", "TaskHandoffList", wire.TaskHandoffListRequest{}, "").Rows
	for _, row := range rows {
		if row.TaskId == made.TaskId {
			m.t.Fatalf("list %+v", rows)
		}
	}
}

func TestWithheldShellKeepsSavedAnswersReadOnly(t *testing.T) {
	t.Parallel()
	m := ready(t, control)
	made := m.create("create-1", "goal")
	m.codex.finish(t, threadOf(made), "saved answer")
	m.is(made, "create-1", "completed")
	running := m.create("running", "new goal")
	m.disconnect()
	m.decide("computer.update-commands", "commands", map[string]any{"commands": "none"})
	m.connect()

	// With commands off no project is offered, and the empty list says why.
	listed := ok[wire.TaskHandoffCatalogue](m.chat, "task.handoff.catalogue", "TaskHandoffCatalogue", wire.Empty{}, "")
	if len(listed.Projects) != 0 || text(listed.Reason) != "TASK_FULL_ACCESS_REQUIRED" {
		t.Fatalf("catalogue %+v", listed)
	}
	rows := ok[wire.TaskHandoffList](m.chat, "task.handoff.list", "TaskHandoffList", wire.TaskHandoffListRequest{}, "").Rows
	if len(rows) != 2 {
		t.Fatalf("list %+v", rows)
	}
	m.result(made, "create-1", "saved answer")
	if seen := m.status(running); seen.Observed || seen.Row.Lifecycle != "running" {
		t.Fatal(seen)
	}
	if out := m.chat.call("task.handoff.create", m.creating("another"), "create-2"); out.Status != "refused" || text(out.Code) != "TASK_FULL_ACCESS_REQUIRED" {
		t.Fatal("create ", out.Status, " ", text(out.Code))
	}
	if stopped := m.ownerStops(running, "running", "owner-stop"); !stopped.Requested || stopped.Receipt.State != "known" {
		t.Fatal(stopped)
	}
	m.reached(2, 2, 0, 1)
	m.disconnect()
	m.decide("computer.update-access", "access", map[string]any{
		"workspaceId": m.folder,
		"access":      "read",
	})
	m.connect()
	m.result(made, "create-1", "saved answer")
	m.removeFolder(made, "create-1")
}

// A fresh journal reader has no provider client. Its first read, the loss of the
// listener and a different listener at the same path all use one live grant.
func TestSavedAnswerSurvivesAReplacedSocket(t *testing.T) {
	t.Parallel()
	m := ready(t, control)
	made := m.create("create-1", "goal")
	m.codex.finish(t, threadOf(made), "saved answer")
	m.is(made, "create-1", "completed")
	m.rights = "see"
	m.replace("retired")
	connections := m.codex.connections()
	check := func() {
		t.Helper()
		rows := ok[wire.TaskHandoffList](m.chat, "task.handoff.list", "TaskHandoffList", wire.TaskHandoffListRequest{}, "").Rows
		if len(rows) != 1 || rows[0].TaskId != made.TaskId {
			t.Fatalf("list %+v", rows)
		}
		if status := m.is(made, "create-1", "completed"); status.Capabilities != (wire.TaskCapabilities{}) {
			t.Fatal(status)
		}
		m.result(made, "create-1", "saved answer")
		for method, body := range map[string]any{
			"task.handoff.create":   m.creating("another"),
			"task.handoff.message":  following(made, "create-1", "correction"),
			"task.handoff.continue": following(made, "create-1", "next"),
			"task.handoff.stop":     stopping(made, "create-1"),
			"task.owner.list":       wire.Empty{},
		} {
			operation := ""
			if method != "task.owner.list" {
				operation = m.next("forbidden")
			}
			out := m.chat.call(method, body, operation)
			if slices.Contains(m.served, method) || out.Status == "ok" || out.Status == "unknown" || out.Data != nil {
				t.Fatal("journal reader served", method, out)
			}
		}
		if m.codex.connections() != connections {
			t.Fatal("a journal read opened a provider connection")
		}
	}
	check()
	// Keep the old inode allocated so the replacement cannot reuse it.
	must(t, os.Rename(m.socket, m.socket+".old"))
	must(t, m.codex.listener.Close())
	m.codex.disconnect()
	check()
	replacement := new(appServer)
	serve(t, m.socket, replacement)
	check()
	if replacement.connections() != 0 {
		t.Fatal("a journal read reached the replacement")
	}
	m.disconnect()
	m.decide("computer.update-git-history", "history", map[string]any{
		"workspaceId": m.folder,
		"approved":    false,
	})
	m.connect()
	m.result(made, "create-1", "saved answer")
	m.removeFolder(made, "create-1")
	m.reached(1, 1, 0, 0)
}

func TestCreateGrantReadsSavedWorkWithoutTheOriginalListener(t *testing.T) {
	t.Parallel()
	m := ready(t, "create")
	made := m.create("create-1", "goal")
	m.codex.finish(t, threadOf(made), "saved answer")
	m.is(made, "create-1", "completed")
	running := m.create("create-2", "another")
	must(t, os.Rename(m.socket, m.socket+".old"))
	must(t, m.codex.listener.Close())
	m.codex.disconnect()
	check := func() {
		t.Helper()
		rows := ok[wire.TaskHandoffList](m.chat, "task.handoff.list", "TaskHandoffList", wire.TaskHandoffListRequest{}, "").Rows
		if len(rows) != 2 || m.operation("create-1").TaskId != made.TaskId {
			t.Fatal(rows)
		}
		m.is(made, "create-1", "completed")
		m.result(made, "create-1", "saved answer")
		if seen := m.status(running); seen.Observed || seen.Row.Lifecycle != "running" {
			t.Fatal(seen)
		}
	}
	check()
	replacement := new(appServer)
	serve(t, m.socket, replacement)
	check()
	// The running task is looked for on the server that listens now, which knows
	// nothing of it and is told to change nothing.
	if replacement.connections() == 0 {
		t.Fatal("no read reached the replacement")
	}
	if told := replacement.mutations(); len(told) != 0 {
		t.Fatal("the replacement was told to change ", told)
	}
	m.reached(2, 2, 0, 0)
}
