//go:build darwin || linux

// The desktop's ordinary Quit comes in the middle of an effect: it says that it
// quits, stops the connector and retires the engine. Quit ends in bounded time,
// leaves no client behind, tells nothing as done that was not, and the next
// engine takes the owner's next request.
package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// quitBound is above what the desktop gives the connector's Stop over a start
// under way: eight seconds.
const quitBound = 12 * time.Second

// pageBound is above the deadline the engine gives one step of the page, twelve
// seconds, which a Quit over a step under way waits out.
const pageBound = 14 * time.Second

// quits is that Quit, as far as the engine sees it.
func (e *engine) quits(client tunnel) {
	e.t.Helper()
	began := time.Now()
	e.disconnects(client)
	e.stop(e.t)
	if took := time.Since(began); took > quitBound {
		e.t.Fatalf("Quit took %s", took)
	}
}

// disconnects is Quit up to the retirement: the desktop says that it quits and
// stops the connector.
func (e *engine) disconnects(client tunnel) {
	e.t.Helper()
	e.push(client, true)
	until := strconv.FormatInt(time.Now().Add(8*time.Second).UnixMilli(), 10)
	stopped := data[wire.ComputerConnectorStopped](e.t, "ComputerConnectorStopped",
		e.ok("computer.connector.stop", wire.ComputerConnectorStop{Kind: "quit", DeadlineMillis: &until}, "quit"))
	if stopped.Status != "done" {
		e.t.Fatalf("Quit's stop: %s %s", stopped.Status, value(stopped.Code))
	}
}

// healthFile is where the client was told to report its address.
func (fx *fixture) healthFile(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(fx.home, "tunnel-client.log"))
	must(t, err)
	named := regexp.MustCompile(`--health\.url-file (\S+)`).FindSubmatch(raw)
	if named == nil {
		t.Fatalf("the client was given no health file: %s", raw)
	}
	return string(named[1])
}

// A Cancel or a Quit ends the client's doctor, which found nothing wrong: the
// start is told as withdrawn, not as a failed doctor. A Cancel's Stop clears the
// saved runtime; a Quit leaves it as it was, and the next launch resumes it.
func TestAStartWithdrawnDuringTheDoctorIsNotToldAsAFailedDoctor(t *testing.T) {
	t.Parallel()
	for name, moment := range map[string]struct{ kind, saved string }{
		"Cancel": {kind: "owner"},
		"Quit":   {kind: "quit", saved: "ready"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fx := newFixture(t)
			client := fx.standIn(t)
			// No folder: the launch then resumes without a folder check.
			e := fx.start(t)
			e.push(client, false)
			e.choose(client)
			e.publish("publish")
			e.connects("connect")
			e.quits(client)

			next := fx.start(t)
			next.publish("publish-next")
			next.push(client, false)
			held := fx.write(t, filepath.Join("home", commandName), "doctor")
			starting := next.start("computer.connector.start", wire.ComputerConnectorStart{Kind: "start"}, "start-again")
			// The first run's connect asked the doctor once.
			fx.asks(t, "doctor", 2)
			if moment.kind == "quit" {
				next.push(client, true)
			}
			deadline := soon(8 * time.Second)
			next.ok("computer.connector.stop", wire.ComputerConnectorStop{Kind: moment.kind, DeadlineMillis: &deadline}, "stop")
			made := data[wire.ComputerConnectorStarted](t, "ComputerConnectorStarted", next.outcome(starting))
			if made.Status != "unknown" || value(made.Code) != "CONNECTOR_START_FAILED" {
				t.Fatalf("the withdrawn start: %s %s", made.Status, value(made.Code))
			}
			_, document := next.publish("publish-after")
			var recorded struct {
				Connectors struct {
					SecureMcp struct{ Runtime *struct{ State string } }
				}
			}
			must(t, json.Unmarshal(document, &recorded))
			state := ""
			if runtime := recorded.Connectors.SecureMcp.Runtime; runtime != nil {
				state = runtime.State
			}
			if state != moment.saved {
				t.Fatalf("the saved runtime is %q", state)
			}
			must(t, os.Remove(held))
			next.stop(t)
			if moment.kind != "quit" {
				return
			}
			last := fx.start(t)
			last.publish("publish-last")
			last.push(client, false)
			if launch := last.resumes("launch", true); value(launch.Outcome) != "started" {
				t.Fatalf("the launch after the Quit: %s %s", launch.Status, value(launch.Outcome))
			}
			last.end(t)
		})
	}
}

// Quit comes while the tunnel client starts, before it reported or right after.
// No client is left, and the next engine starts the connection.
func TestAQuitDuringATunnelStartLeavesNoClientAndTheNextOneStarts(t *testing.T) {
	t.Parallel()
	for name, reported := range map[string]bool{"before the client reports": false, "right after it reported": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fx := newFixture(t)
			client := fx.standIn(t)
			e := fx.start(t)
			e.approve(fx.workspace, "read")
			e.push(client, false)
			e.choose(client)
			hold := fx.write(t, filepath.Join("home", holdName), "")
			connecting := e.start("computer.connector.connect", saved, "connect")
			address := fx.begun(t, 1)
			if reported {
				health := fx.healthFile(t)
				must(t, os.Remove(hold))
				until(t, "the client's report", func() bool {
					_, err := os.Lstat(health)
					return err == nil
				})
			}
			e.quits(client)
			gone(t, address)
			// The start's own answer came before the engine left, or never.
			if answer, answered := e.told(connecting); answered && answer.Status == "ok" {
				made := data[wire.ComputerConnectorConnected](t, "ComputerConnectorConnected", answer)
				if !reported && made.Status == "done" {
					t.Fatalf("a start whose client never reported is told as done: %+v", made)
				}
				t.Logf("the start answered %s %s", made.Status, value(made.Code))
			}
			if !reported {
				must(t, os.Remove(hold))
			}

			next := fx.start(t)
			next.publish("publish-next")
			next.push(client, false)
			if ran := fx.runs(t); len(ran) != 1 || next.connection().Running {
				t.Fatalf("the client ran %d times before anything was asked", len(ran))
			}
			launch := next.resumes("launch", true)
			if value(launch.Outcome) != "started" {
				if got := next.starts("start", "owner"); got != "done" {
					t.Fatalf("the start after the launch %s %s: %s", launch.Status, value(launch.Outcome), got)
				}
			}
			if ran := fx.runs(t); len(ran) != 2 || !next.connection().Running {
				t.Fatalf("after the launch %s %s the client ran %d times", launch.Status, value(launch.Outcome), len(ran))
			}
			next.end(t)
			gone(t, fx.runs(t)[1])
		})
	}
}

// Quit comes with the one Send of a connection check authorized and not
// reported. The next engine neither authorizes it again nor tells it as
// verified, and takes a new check.
func TestAQuitDuringAConnectionCheckNeverSendsItAgain(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	e := fx.start(t)
	e.approve(fx.workspace, "read")
	c := e.connect()
	address := fx.runs(t)[0]
	now := e.app("select-app", c.opened.Endpoint.Binding.ConnectorGeneration)
	if sent := e.armed(attempt, now.selection()); !sent.SendAuthorized {
		t.Fatalf("dispatch: %+v", sent)
	}
	// The MCP process leaves as its client goes.
	c.ok("computer.member.leave", wire.ComputerMemberLeave{}, "")
	e.quits(fx.standIn(t))
	gone(t, address)

	next, joined := again(t, fx)
	next.checksAnew(joined)
	next.end(t)
}

// checksAnew requires that the check left with its Send authorized stays that
// way, and that a new one of the owner is sent once and confirmed.
func (e *engine) checksAnew(c *connector) {
	t := e.t
	t.Helper()
	advance := func(id, stage, operation string) wire.Outcome {
		t.Helper()
		return e.call("computer.check.advance", wire.ComputerCheckAdvanceRequest{OperationId: id, Stage: stage}, operation)
	}
	unsent := func(operation string) {
		t.Helper()
		if got := advance(attempt, "dispatch", operation); got.Status == "ok" {
			t.Fatalf("the Send of the interrupted check was authorized again: %s", got.Data)
		}
	}
	unsent("dispatch-again")
	if got := advance(attempt, "confirm", "confirm-old"); got.Status == "ok" {
		t.Fatalf("the interrupted check was confirmed: %s", got.Data)
	}
	if seen := data[wire.ComputerCheckObserveResponse](t, "ComputerCheckObserveResponse",
		e.ok("computer.check.observe", wire.ComputerCheckObserveRequest{OperationId: attempt}, "")); seen.Phase == "verified" {
		t.Fatalf("observed: %+v", seen)
	}

	const second = "00000000-0000-4000-8000-0000000000d2"
	now := e.app("select-app-again", c.opened.Endpoint.Binding.ConnectorGeneration)
	selection := now.selection()
	selection.OperationId = second
	if sent := e.armed(second, selection); !sent.SendAuthorized {
		t.Fatalf("the new check: %+v", sent)
	}
	unsent("dispatch-beside")
	if got := advance(second, "sent", "sent"); got.Status != "ok" {
		t.Fatalf("sent: %s %s", got.Status, value(got.Code))
	}
	c.ok("computer.connector.verify", wire.ComputerConnectorVerify{Challenge: now.Connectors.SecureMcp.Challenge.Value,
		WorkspaceId: c.folder, CallId: c.callID()}, "")
	if done := data[wire.ComputerCheckAdvanceResponse](t, "ComputerCheckAdvanceResponse", advance(second, "confirm", "confirm")); done.Phase != "verified" {
		t.Fatalf("confirm: %+v", done)
	}
	unsent("dispatch-after")
}

// Quit comes while a chat turn waits for the page, to prepare it or for the
// answer of its Send. The engine does not call the turn retired: it answers that
// the retirement is unknown, the desktop closes the pipe and the engine leaves
// within its deadline for the page. The next one asks the page for nothing of
// the turn, shows no answer and takes a new one.
func TestAQuitWhileAChatTurnWaitsForThePageSendsNothingAgain(t *testing.T) {
	t.Parallel()
	for name, moment := range map[string]struct {
		sends int
		reach func(*page)
	}{
		"to prepare it": {0, func(p *page) { p.asks("prepare") }},
		"with the Send asked": {1, func(p *page) {
			p.prepares()
			p.verifies()
			p.asks("send")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fx := newFixture(t)
			client := fx.standIn(t)
			e := fx.start(t)
			e.push(client, false)
			p := &page{e: e}
			turn := p.creates("first")
			dispatched := p.dispatch(turn.HandleId, "send-first")
			moment.reach(p)

			began := time.Now()
			e.disconnects(client)
			handoff := "handoff-" + e.context.BackendGeneration
			if got := e.call("core.retirement.prepare", wire.CoreRetirementPrepare{HandoffId: handoff}, "retire-"+handoff); got.Status == "ok" {
				t.Fatalf("an engine with a turn under way is told as retired: %s", got.Data)
			}
			e.leaves(t)
			if took := time.Since(began); took > pageBound {
				t.Fatalf("Quit took %s", took)
			} else {
				t.Logf("Quit took %s", took)
			}
			// The page answered nothing: the dispatch may not say that it went well.
			if answer, answered := e.told(dispatched); answered && answer.Status == "ok" {
				t.Fatalf("the interrupted dispatch is told as done: %s", answer.Data)
			}

			// Anything the next run would send by itself is read here too: the
			// Quit above leaves this test little time of its own.
			next := &page{e: fx.start(t)}
			next.forgets(turn.HandleId, "send-after-quit")
			history := data[wire.ChatHistoryPage](t, "ChatHistoryPage", next.e.ok("chat.history.list", wire.ChatHistoryListRequest{}, ""))
			if len(history.Entries) != 0 {
				t.Fatalf("an answer is kept of a turn that had none: %+v", history)
			}
			next.answers()
			if p.sends != moment.sends || next.sends != 1 {
				t.Fatalf("%d sends of the first turn, %d of the next run", p.sends, next.sends)
			}
			next.e.end(t)
		})
	}
}

// leaves closes the pipe of an engine that could not be retired and requires
// that its process goes. Its exit code tells of the answers it could not give.
func (e *engine) leaves(t *testing.T) {
	t.Helper()
	e.ended = true
	must(t, e.input.Close())
	select {
	case <-e.exited:
		t.Logf("the engine left with %v", e.exit)
	case <-time.After(answerBound):
		t.Fatal("the engine did not leave")
	}
}
