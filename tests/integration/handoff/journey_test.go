//go:build darwin || linux

package handoff_test

import (
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// The journeys of one coding task as ChatGPT makes them, over a connector of the
// real engine. Each counts what reached Codex: an effect arrives once.

// control is the right to change a task, which gives the right to see it.
const control = "control"

// ready is a machine whose owner approved the route and whose connector runs.
func ready(t *testing.T, rights string) *machine {
	t.Helper()
	m := newMachine(t, rights)
	m.start()
	m.approve()
	m.connect()
	return m
}

// soon is the deadline of a change, which has 29 s at most.
func soon() string { return strconv.FormatInt(time.Now().Add(20*time.Second).UnixMilli(), 10) }

// listedID is the ID under which the project of the case is listed. It is asked
// for once, so that a case counts no request of its own to Codex.
func (m *machine) listedID() string {
	m.t.Helper()
	if id, known := m.listed[m.projectID]; known {
		return id
	}
	asked := m.chat.call("task.handoff.catalogue", wire.Empty{}, "")
	if asked.Status != "ok" {
		return "p-not-listed" // The start fails as the list did.
	}
	for _, project := range read[wire.TaskHandoffCatalogue](m.t, "TaskHandoffCatalogue", asked).Projects {
		m.listed[m.projectID] = project.ProjectId
		return project.ProjectId
	}
	return "p-not-listed"
}

func (m *machine) creating(message string) wire.TaskHandoffCreate {
	return wire.TaskHandoffCreate{
		DeadlineMillis:   soon(),
		ProjectId:        m.listedID(),
		ExpectedRevision: revision,
		Message:          message,
	}
}

func following(at wire.TaskHandoffMutation, dispatch, message string) wire.TaskHandoffFollow {
	return wire.TaskHandoffFollow{
		DeadlineMillis: soon(),
		TaskId:         at.TaskId,
		DispatchId:     dispatch,
		Message:        message,
	}
}

func stopping(at wire.TaskHandoffMutation, dispatch string) wire.TaskHandoffStop {
	return wire.TaskHandoffStop{
		DeadlineMillis: soon(),
		TaskId:         at.TaskId,
		DispatchId:     dispatch,
	}
}

// mutation is the data of a change, which an unknown and a refused one carry too.
func (m *machine) mutation(method string, body any, operation, status string) wire.TaskHandoffMutation {
	m.t.Helper()
	outcome := m.chat.call(method, body, operation)
	if outcome.Status != status {
		m.t.Fatal(method, " ", outcome.Status, " ", text(outcome.Code), " ", string(outcome.Data))
	}
	return read[wire.TaskHandoffMutation](m.t, "TaskHandoffMutation", outcome)
}

// create starts a task whose turn Codex answered.
func (m *machine) create(operation, goal string) wire.TaskHandoffMutation {
	m.t.Helper()
	made := m.mutation("task.handoff.create", m.creating(goal), operation, "ok")
	if !made.Accepted || made.Receipt.State != "known" || text(made.DispatchId) != operation || text(made.Receipt.Reference.TurnId) == "" {
		m.t.Fatalf("created %+v", made)
	}
	return made
}

func (m *machine) status(at wire.TaskHandoffMutation) wire.TaskHandoffStatus {
	m.t.Helper()
	return ok[wire.TaskHandoffStatus](m.chat, "task.handoff.status", "TaskHandoffStatus", wire.TaskHandoffStatusRequest{TaskId: at.TaskId}, "")
}

// Only poll status. Collection of a lost reply can own the turnstile
// while the caller reads the previous row. Never resend the effect.
func (m *machine) observed(at wire.TaskHandoffMutation) wire.TaskHandoffStatus {
	m.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		seen := m.status(at)
		if seen.Observed || time.Now().After(deadline) {
			return seen
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// is requires what a status says of the task now, seen at Codex.
func (m *machine) is(at wire.TaskHandoffMutation, dispatch, lifecycle string) wire.TaskHandoffStatus {
	m.t.Helper()
	seen := m.observed(at)
	if text(seen.Row.DispatchId) != dispatch || seen.Row.Lifecycle != lifecycle || seen.Row.Pending != nil || !seen.Observed {
		m.t.Fatalf("status %+v pending %s, want %s %s", seen, text(seen.Row.Pending), dispatch, lifecycle)
	}
	return seen
}

func (m *machine) operation(id string) wire.TaskHandoffOperation {
	m.t.Helper()
	return ok[wire.TaskHandoffOperation](m.chat, "task.handoff.operation", "TaskHandoffOperation", wire.TaskHandoffOperationRequest{OperationId: id}, "")
}

func (m *machine) result(at wire.TaskHandoffMutation, dispatch, want string) {
	m.t.Helper()
	got := ok[wire.TaskHandoffResult](m.chat, "task.handoff.result", "TaskHandoffResult", wire.TaskHandoffResultRequest{
		TaskId:     at.TaskId,
		DispatchId: dispatch,
	}, "")
	if got.Text != want || !got.Retained || got.Lifecycle != "completed" {
		m.t.Fatalf("result %+v", got)
	}
}

// unread requires a completed turn whose result has no text, and is not held as
// the one it gave.
func (m *machine) unread(at wire.TaskHandoffMutation, dispatch string) {
	m.t.Helper()
	got := ok[wire.TaskHandoffResult](m.chat, "task.handoff.result", "TaskHandoffResult", wire.TaskHandoffResultRequest{
		TaskId:     at.TaskId,
		DispatchId: dispatch,
	}, "")
	if got.Text != "" || got.Retained || got.Lifecycle != "completed" {
		m.t.Fatalf("result %+v", got)
	}
}

// refused requires that a change was not made, and says why.
func (m *machine) refused(method string, body any, operation, code string) {
	m.t.Helper()
	if outcome := m.chat.call(method, body, operation); outcome.Status == "ok" || outcome.Status == "unknown" || text(outcome.Code) != code {
		m.t.Fatal(method, " ", outcome.Status, " ", text(outcome.Code), " ", string(outcome.Data), ", want ", code)
	}
}

// reached requires exactly these effects at Codex, over all engines so far.
// loads is given where a continue was sent: it loads its thread once.
func (m *machine) reached(threads, turns, corrections, stops int, loads ...int) {
	m.t.Helper()
	want := map[string]int{
		"thread/start":   threads,
		"turn/start":     turns,
		"turn/steer":     corrections,
		"turn/interrupt": stops,
	}
	for _, times := range loads {
		want["thread/resume"] = times
	}
	maps.DeleteFunc(want, func(_ string, times int) bool { return times == 0 })
	if got := m.codex.mutations(); !maps.Equal(got, want) {
		m.t.Fatal("Codex got ", got, ", want ", want)
	}
}

// handoffs are the methods of the handoff the connector offers.
func (m *machine) handoffs() (offered []string) {
	for _, method := range m.served {
		if strings.HasPrefix(method, "task.handoff.") {
			offered = append(offered, method)
		}
	}
	return offered
}

func threadOf(made wire.TaskHandoffMutation) string { return text(made.Receipt.Reference.ThreadId) }

func TestALaunchWithoutTheRightServesNoHandoff(t *testing.T) {
	t.Parallel()
	m := ready(t, "")
	for _, method := range []string{"catalogue", "list", "status", "result", "operation", "create", "message", "continue", "stop"} {
		operation := ""
		if slices.Contains([]string{"create", "message", "continue", "stop"}, method) {
			operation = method
		}
		for name, over := range map[string]*line{
			"the connector": m.chat,
			"the window":    m.engine.line,
		} {
			if outcome := over.call("task.handoff."+method, wire.Empty{}, operation); outcome.Status == "ok" || outcome.Data != nil {
				t.Error(method, " was served over ", name, ": ", outcome.Status, " ", text(outcome.Code))
			}
		}
	}
	// The MCP process makes its tools from what the connector offers.
	if offered := m.handoffs(); len(offered) != 0 {
		t.Error("offered ", offered)
	}
	m.reached(0, 0, 0, 0)
}

func TestATaskIsCreatedAndFollowedOverAnotherConnector(t *testing.T) {
	t.Parallel()
	m := ready(t, control)
	if offered := m.handoffs(); len(offered) != 9 {
		t.Fatal("offered ", offered)
	}
	projects := ok[wire.TaskHandoffCatalogue](m.chat, "task.handoff.catalogue", "TaskHandoffCatalogue", wire.Empty{}, "").Projects
	if len(projects) != 1 || projects[0].ProjectId != m.listedID() || projects[0].ProjectId == m.projectID || projects[0].Folder != m.project || text(projects[0].Revision) != revision ||
		!projects[0].Control || !projects[0].Capabilities.Create {
		t.Fatalf("projects %+v", projects)
	}
	stale := m.creating("goal")
	stale.ExpectedRevision = "2222222222222222222222222222222222222222"
	m.refused("task.handoff.create", stale, "stale", "TASK_REVISION_CHANGED")
	made := m.create("create-1", "goal")
	m.is(made, "create-1", "running")

	m.reconnect()
	rows := ok[wire.TaskHandoffList](m.chat, "task.handoff.list", "TaskHandoffList", wire.TaskHandoffListRequest{}, "").Rows
	if len(rows) != 1 || rows[0].TaskId != made.TaskId || rows[0].Lifecycle != "running" {
		t.Fatalf("list %+v", rows)
	}
	if seen := m.is(made, "create-1", "running"); text(seen.Reference.TurnId) != text(made.Receipt.Reference.TurnId) {
		t.Fatalf("another turn %+v", seen.Reference)
	}
	if stored := m.operation("create-1"); stored.TaskId != made.TaskId || stored.Receipt.State != "known" {
		t.Fatalf("operation %+v", stored)
	}
	m.codex.finish(t, threadOf(made), "the answer")
	m.is(made, "create-1", "completed")
	m.result(made, "create-1", "the answer")
	m.reached(1, 1, 0, 0)
}

func TestTheShopKeepsFreeDeliveryAcrossADisconnect(t *testing.T) {
	t.Parallel()
	m := newMachine(t, control)
	// Exercise the actual host's shell availability before the task launch.
	m.withholdShell = runtime.GOOS == "darwin"
	m.start()
	m.approveCommands("workspace")
	m.connect()
	const path = "delivery.py"
	const before = "if price:\n    show(price)\n"
	const after = "if price is not None:\n    show(price)\n"
	must(t, os.WriteFile(filepath.Join(m.project, path), []byte(before), 0600))
	ex := m.execution
	readFile := func() wire.ComputerReadResponse {
		t.Helper()
		return ok[wire.ComputerReadResponse](m.chat, "computer.workspace.read", "ComputerReadResponse", map[string]any{
			"ownerId":       ex.OwnerId,
			"sessionId":     ex.SessionId,
			"taskId":        ex.TaskId,
			"taskEpoch":     ex.TaskEpoch,
			"participantId": ex.ParticipantId,
			"turnId":        ex.TurnId,
			"generation":    ex.Generation,
			"callId":        m.next("read"),
			"workspaceId":   m.folder,
			"relativePath":  path,
		}, "")
	}
	file := readFile()
	if file.Text != before {
		t.Fatalf("delivery rule %q", file.Text)
	}
	edit := wire.ComputerConnectorEdit{
		Execution:      ex,
		CallId:         m.next("edit"),
		WorkspaceId:    m.folder,
		RelativePath:   path,
		ExpectedSHA256: file.Sha256,
		Edits:          []wire.ComputerTextEdit{{OldText: "if price:", NewText: "if price is not None:"}},
	}
	changed := ok[wire.ComputerConnectorMutationResponse](m.chat, "computer.workspace.edit", "ComputerConnectorMutationResponse", edit, "fix-delivery")
	if changed.Phase != "completed" || changed.Receipt == nil || changed.Receipt.Replacements != 1 || readFile().Text != after {
		t.Fatalf("delivery edit %+v", changed)
	}
	start := m.chat.call("computer.process.start", wire.ComputerConnectorProcessStart{
		Execution:   ex,
		CallId:      m.next("command"),
		WorkspaceId: &m.folder,
		RelativeCwd: ".",
		Command:     "grep -q 'if price is not None:' delivery.py",
		Write:       new(false),
	}, "check-delivery")
	if runtime.GOOS == "darwin" {
		if start.Status != "unavailable" || text(start.Code) != "capability_unavailable" {
			t.Fatalf("unexpected command outcome %s %s", start.Status, text(start.Code))
		}
	} else {
		if start.Status != "ok" {
			t.Fatalf("command %s %s %s", start.Status, text(start.Code), text(start.NativeRefusalReason))
		}
		command := read[wire.ComputerConnectorProcessStarted](t, "ComputerConnectorProcessStarted", start)
		deadline := time.Now().Add(10 * time.Second)
		for {
			result := ok[wire.ComputerConnectorProcessResult](m.chat, "computer.process.read", "ComputerConnectorProcessResult",
				wire.ComputerConnectorProcessRead{
					Execution:    ex,
					CallId:       m.next("poll"),
					OperationId:  "check-delivery",
					Handle:       command.Handle,
					StdoutOffset: "0",
					StderrOffset: "0",
				}, "")
			if result.State != "running" {
				if result.ExitCode == nil || *result.ExitCode != 0 {
					t.Fatalf("delivery check %+v", result)
				}
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("delivery check did not exit")
			}
			time.Sleep(20 * time.Millisecond)
		}
	}

	// A workspace shell cannot cover this provider's broad reads.
	m.refused("task.handoff.create", m.creating("Check delivery"), "restricted", "TASK_FULL_ACCESS_REQUIRED")
	m.reached(0, 0, 0, 0)
	m.disconnect()
	m.withholdShell = false
	m.decide("computer.update-commands", "commands", map[string]any{"commands": "full"})
	m.route(time.Hour)
	m.connect()
	const operation = "check-shop"
	request := m.creating("Check that delivery.py displays free delivery at zero.")
	made := m.mutation("task.handoff.create", request, operation, "ok")
	m.is(made, operation, "running")
	m.disconnect()
	m.codex.finish(t, threadOf(made), "Zero now displays free delivery.")
	m.connect()
	again := m.mutation("task.handoff.create", request, operation, "ok")
	if again.TaskId != made.TaskId || threadOf(again) != threadOf(made) {
		t.Fatal("the repeated request returned another task or thread")
	}
	m.is(made, operation, "completed")
	m.result(made, operation, "Zero now displays free delivery.")
	m.reached(1, 1, 0, 0)
}

func TestContinueLoadsAnIdleThread(t *testing.T) {
	t.Parallel()
	for _, fault := range []string{"success", "refused", "lost", "folder", "thread folder", "thread model"} {
		t.Run(fault, func(t *testing.T) {
			m := ready(t, control)
			made := m.create("create-1", "goal")
			id := threadOf(made)
			m.codex.finish(t, id, "first answer")
			m.is(made, "create-1", "completed")
			m.codex.unload(t, id, fault)
			if fault == "lost" {
				m.codex.drop("thread/resume")
			}
			body := following(made, "create-1", "next")
			if fault == "success" {
				next := m.mutation("task.handoff.continue", body, "continue-1", "ok")
				if threadOf(next) != id || len(m.codex.turns(id)) != 2 {
					t.Fatal(next)
				}
				m.reached(1, 2, 0, 0, 1)
			} else {
				m.refused("task.handoff.continue", body, "continue-1", "TASK_NOT_SENT")
				if stored := m.operation("continue-1"); stored.Receipt.State != "refused" || stored.Receipt.Code != "TASK_NOT_SENT" {
					t.Fatal(stored)
				}
				if seen := m.is(made, "create-1", "completed"); !seen.Capabilities.Continue {
					t.Fatal(seen)
				}
				m.reached(1, 1, 0, 0, 1)
				m.create("create-2", "use the free folder")
				m.reached(2, 2, 0, 0, 1)
			}
		})
	}
}

func TestATaskIsCorrectedAndContinued(t *testing.T) {
	t.Parallel()
	m := ready(t, control)
	made := m.create("create-1", "goal")
	if sent := m.mutation("task.handoff.message", following(made, "create-1", "correction"), "message-1", "ok"); sent.Receipt.State != "known" {
		t.Fatalf("message %+v", sent)
	}
	m.refused("task.handoff.continue", following(made, "create-1", "too early"), "early", "TASK_STATE_REFUSED")
	m.codex.finish(t, threadOf(made), "first answer")
	m.is(made, "create-1", "completed")
	m.refused("task.handoff.message", following(made, "create-1", "too late"), "late", "TASK_STATE_REFUSED")

	next := m.mutation("task.handoff.continue", following(made, "create-1", "next"), "continue-1", "ok")
	if next.TaskId != made.TaskId || text(next.DispatchId) != "continue-1" || threadOf(next) != threadOf(made) {
		t.Fatalf("continue %+v", next)
	}
	m.refused("task.handoff.message", following(made, "create-1", "to the first turn"), "old", "TASK_DISPATCH_CHANGED")
	m.codex.finish(t, threadOf(made), "second answer")
	m.is(made, "continue-1", "completed")
	m.result(made, "continue-1", "second answer")
	turns := m.codex.turns(threadOf(made))
	if len(turns) != 2 || !slices.Equal(turns[0].inputs, []string{"goal", "correction"}) || !slices.Equal(turns[1].inputs, []string{"next"}) {
		t.Fatal(turns)
	}
	// The same operations again only answer.
	m.mutation("task.handoff.message", following(made, "create-1", "correction"), "message-1", "ok")
	m.mutation("task.handoff.continue", following(made, "create-1", "next"), "continue-1", "ok")
	m.reached(1, 2, 1, 0, 1)
}

func (m *machine) stops(at wire.TaskHandoffMutation, dispatch, operation, status string) wire.TaskHandoffStopped {
	m.t.Helper()
	outcome := m.chat.call("task.handoff.stop", stopping(at, dispatch), operation)
	if outcome.Status != status {
		m.t.Fatal("stop ", outcome.Status, " ", text(outcome.Code), " ", string(outcome.Data))
	}
	return read[wire.TaskHandoffStopped](m.t, "TaskHandoffStopped", outcome)
}

// Asked for, taken by Codex and ended are three facts.
func TestAStopSaysWhatIsKnownOfIt(t *testing.T) {
	t.Parallel()
	t.Run("taken and then ended", func(t *testing.T) {
		t.Parallel()
		m := ready(t, control)
		made := m.create("create-1", "goal")
		if stopped := m.stops(made, "create-1", "stop-1", "ok"); !stopped.Requested || stopped.Receipt.State != "known" || stopped.Ended {
			t.Fatalf("stop %+v", stopped)
		}
		if seen := m.is(made, "create-1", "running"); !seen.Row.CancelRequested || seen.Capabilities.Message {
			t.Fatalf("status %+v", seen)
		}
		m.codex.interrupt(t, threadOf(made))
		if stopped := m.stops(made, "create-1", "stop-1", "ok"); !stopped.Ended {
			t.Fatalf("the same stop later %+v", stopped)
		}
		m.is(made, "create-1", "interrupted")
		m.reached(1, 1, 0, 1)
	})
	t.Run("the turn completes first", func(t *testing.T) {
		t.Parallel()
		m := ready(t, control)
		made := m.create("create-1", "goal")
		arrived, run := m.codex.delay("turn/interrupt")
		asked := m.chat.ask("task.handoff.stop", stopping(made, "create-1"), "stop-1")
		m.await(arrived, asked)
		m.codex.finish(t, threadOf(made), "finished anyway")
		run()
		answer := <-asked
		if answer == nil || answer.Result == nil || answer.Result.Status != "unknown" {
			t.Fatal("stop ", told(answer))
		}
		// If collection holds the turnstile, the stop can return before
		// the final observation. Only that observation settles its receipt.
		stopped := read[wire.TaskHandoffStopped](t, "TaskHandoffStopped", *answer.Result)
		code := text(answer.Result.Code)
		if !stopped.Requested || stopped.Ended && code != "TASK_OUTCOME_NEVER_KNOWN" || !stopped.Ended && code != "TASK_OUTCOME_UNKNOWN" {
			t.Fatal("stop ", told(answer))
		}
		m.is(made, "create-1", "completed")
		if stored := m.operation("stop-1"); stored.Receipt.State != "outcome_unknown" || stored.Receipt.Code != "TASK_OUTCOME_NEVER_KNOWN" {
			t.Fatalf("stop after completion %+v", stored)
		}
		m.result(made, "create-1", "finished anyway")
		m.reached(1, 1, 0, 1)
	})
}

// The answer to the start is lost. Asked again, in this run and in the next, the
// operation is never sent again; its turn is found by the message it was sent
// with, by reading only.
func TestALostStartIsFoundAndNeverRepeated(t *testing.T) {
	t.Parallel()
	for _, how := range []string{"killed", "retired"} {
		t.Run("the engine is "+how, func(t *testing.T) {
			t.Parallel()
			m := ready(t, control)
			m.codex.drop("turn/start")
			made := m.mutation("task.handoff.create", m.creating("goal"), "create-1", "unknown")
			if !made.Accepted || made.Receipt.State != "outcome_unknown" {
				t.Fatalf("lost %+v", made)
			}
			m.reached(1, 1, 0, 0)
			m.replace(how)
			if stored := m.operation("create-1"); stored.Receipt.State != "outcome_unknown" {
				t.Fatalf("an operation read looks at nothing: %+v", stored)
			}
			m.is(made, "create-1", "running")
			again := m.mutation("task.handoff.create", m.creating("goal"), "create-1", "ok")
			if again.TaskId != made.TaskId || again.Receipt.State != "known" {
				t.Fatalf("the repeat %+v", again)
			}
			m.codex.finish(t, threadOf(again), "done")
			m.is(made, "create-1", "completed")
			m.result(made, "create-1", "done")
			m.reached(1, 1, 0, 0)
		})
	}
	// The next engine holds no proof until Codex is checked again, and the lost
	// start is looked for all the same.
	t.Run("before Codex is checked again", func(t *testing.T) {
		t.Parallel()
		m := ready(t, control)
		m.codex.drop("turn/start")
		made := m.mutation("task.handoff.create", m.creating("goal"), "create-1", "unknown")
		m.restart("killed")
		m.connect()
		m.is(made, "create-1", "running")
		if stored := m.operation("create-1"); stored.Receipt.State != "known" {
			t.Fatalf("operation %+v", stored)
		}
		m.reached(1, 1, 0, 0)
	})
	t.Run("Codex runs it later", func(t *testing.T) {
		t.Parallel()
		m := ready(t, control)
		arrived, run := m.codex.delay("turn/start")
		asked := m.chat.ask("task.handoff.create", m.creating("goal"), "create-1")
		m.await(arrived, asked)
		m.codex.disconnect()
		answer := <-asked
		if answer == nil || answer.Result == nil || answer.Result.Status != "unknown" {
			t.Fatal("lost ", told(answer))
		}
		made := read[wire.TaskHandoffMutation](t, "TaskHandoffMutation", *answer.Result)
		// Nothing says that it will not run, so it is not known and the folder is
		// taken.
		m.replace("killed")
		if seen := m.status(made); text(seen.Row.Pending) != "create" || seen.Observed || seen.Capabilities != (wire.TaskCapabilities{}) {
			t.Fatalf("status %+v", seen)
		}
		m.refused("task.handoff.create", m.creating("another"), "create-2", "TASK_PROJECT_BUSY")
		run()
		m.is(made, "create-1", "running")
		m.reached(1, 1, 0, 0)
	})
}

// The engine goes while the task runs. The next one follows, continues and stops
// it.
func TestATaskOutlivesItsEngine(t *testing.T) {
	t.Parallel()
	for _, how := range []string{"killed", "retired"} {
		t.Run(how, func(t *testing.T) {
			t.Parallel()
			m := ready(t, control)
			made := m.create("create-1", "goal")
			m.replace(how)
			m.is(made, "create-1", "running")
			m.codex.finish(t, threadOf(made), "answered without an engine")
			m.is(made, "create-1", "completed")
			m.result(made, "create-1", "answered without an engine")
			m.mutation("task.handoff.continue", following(made, "create-1", "next"), "continue-1", "ok")
			m.replace(how)
			if stopped := m.stops(made, "continue-1", "stop-1", "ok"); !stopped.Requested || stopped.Receipt.State != "known" {
				t.Fatalf("stop %+v", stopped)
			}
			m.codex.interrupt(t, threadOf(made))
			m.is(made, "continue-1", "interrupted")
			for operation, method := range map[string]string{
				"create-1":   "create",
				"continue-1": "continue",
			} {
				if stored := m.operation(operation); stored.Action != method || stored.Receipt.State != "known" {
					t.Fatalf("%s %+v", operation, stored)
				}
			}
			m.reached(1, 2, 0, 1, 1)
		})
	}
	t.Run("killed under the start", func(t *testing.T) {
		t.Parallel()
		m := ready(t, control)
		arrived, release := m.codex.hold("turn/start")
		asked := m.chat.ask("task.handoff.create", m.creating("goal"), "create-1")
		m.await(arrived, asked)
		m.engine.kill()
		release()
		m.start()
		m.engine.push()
		m.publish()
		m.selectCodex(m.version)
		m.connect()
		// The caller got no answer: the same request again is how it learns.
		again := m.chat.call("task.handoff.create", m.creating("goal"), "create-1")
		made := read[wire.TaskHandoffMutation](t, "TaskHandoffMutation", again)
		m.is(made, "create-1", "running")
		m.reached(1, 1, 0, 0)
	})
}

// Codex made the thread, and its account changed before the turn was asked for. No
// worker runs, and the folder is free in the same engine.
func TestAnAccountChangeBeforeTheTurnLeavesTheFolderFree(t *testing.T) {
	t.Parallel()
	m := ready(t, control)
	arrived, release := m.codex.hold("thread/start")
	asked := m.chat.ask("task.handoff.create", m.creating("goal"), "create-1")
	m.await(arrived, asked)
	m.codex.changeAccount()
	release()
	if answer := <-asked; answer == nil || answer.Result == nil || answer.Result.Status != "refused" || text(answer.Result.Code) != "TASK_NOT_SENT" {
		t.Fatal("create ", told(answer))
	}
	m.reached(1, 0, 0, 0)
	m.create("create-2", "another goal")
	m.reached(2, 1, 0, 0)
}

func TestAFolderTakesOneTask(t *testing.T) {
	t.Parallel()
	m := ready(t, control)
	asked := map[string]<-chan *wire.Response{}
	for _, operation := range []string{"create-1", "create-2"} {
		asked[operation] = m.chat.ask("task.handoff.create", m.creating("goal of "+operation), operation)
	}
	var made []wire.TaskHandoffMutation
	for operation, answer := range asked {
		response := <-answer
		if response == nil || response.Result == nil {
			t.Fatal(operation, " was not answered")
		}
		if outcome := *response.Result; outcome.Status == "ok" {
			made = append(made, read[wire.TaskHandoffMutation](t, "TaskHandoffMutation", outcome))
		} else if outcome.Status != "refused" || text(outcome.Code) != "TASK_PROJECT_BUSY" {
			t.Fatal(operation, " ", outcome.Status, " ", text(outcome.Code))
		}
	}
	if len(made) != 1 {
		t.Fatalf("%d tasks write to one folder", len(made))
	}
	m.reached(1, 1, 0, 0)
	m.codex.finish(t, threadOf(made[0]), "done")
	m.is(made[0], text(made[0].DispatchId), "completed")
	m.create("create-3", "another goal")
	m.refused("task.handoff.continue", following(made[0], text(made[0].DispatchId), "next"), "continue-1", "TASK_PROJECT_BUSY")
	m.reached(2, 2, 0, 0)
}
