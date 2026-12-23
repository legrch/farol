//go:build darwin || linux

// The engine dies between two steps of an effect that leaves it. Each test
// brings it to the moment by something it can see, kills it, starts the next one
// over the same profile and requires that nothing is repeated, that nothing is
// told as done that was not proven, and that the owner can go on. A tool call
// under way and the engine's own opening are in dying_test.go, the desktop's
// Quit in quitting_test.go.
package engine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// otherID is the second folder of a test.
const otherID = "00000000-0000-4000-8000-0000000000a2"

// until waits for a fact to be seen.
func until(t *testing.T, what string, seen func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !seen(); time.Sleep(100 * time.Microsecond) {
		if time.Now().After(deadline) {
			t.Fatal("never seen: " + what)
		}
	}
}

// told is the answer a caller got to a request of an engine that has ended.
func (p *peer) told(id string) (wire.Outcome, bool) {
	p.t.Helper()
	deadline := time.After(answerBound)
	for {
		if response, ok := p.pending[id]; ok && response.Result != nil {
			return *response.Result, true
		}
		select {
		case response, open := <-p.responses:
			if !open {
				return wire.Outcome{}, false
			}
			if response.Id != nil {
				p.pending[*response.Id] = response
			}
		case <-deadline:
			p.t.Fatal("the wire of the ended engine stays open")
		}
	}
}

// files is every file the engine keeps, by what a write of it changes.
func (fx *fixture) files() map[string]string {
	found := map[string]string{}
	for _, root := range []string{fx.state, fx.home} {
		// A file that goes while it is looked at is a change like any other.
		_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if info, err := entry.Info(); err == nil {
				found[path] = fmt.Sprint(info.Size(), info.ModTime().UnixNano(), info.Sys().(*syscall.Stat_t).Ino)
			}
			return nil
		})
	}
	return found
}

func changed(before, now map[string]string) bool {
	if len(before) != len(now) {
		return true
	}
	for path, held := range now {
		if before[path] != held {
			return true
		}
	}
	return false
}

// folders are the folders the saved document approves, by their identity.
func folders(t *testing.T, document []byte) map[string]bool {
	t.Helper()
	var held struct {
		Computer struct {
			Workspaces []struct{ WorkspaceId string }
		}
	}
	if err := json.Unmarshal(document, &held); err != nil {
		t.Fatalf("the document is torn: %v: %q", err, document)
	}
	approved := map[string]bool{}
	for _, workspace := range held.Computer.Workspaces {
		approved[workspace.WorkspaceId] = true
	}
	return approved
}

// addition approves one more folder, as the owner does.
func addition(t *testing.T, fx *fixture, folder string) wire.SettingsDocumentChange {
	t.Helper()
	device, inode := identity(t, folder)
	raw, err := json.Marshal(map[string]any{"id": otherID, "home": fx.home, "root": folder, "label": "Other", "access": "read",
		"rootIdentity": map[string]string{"device": strconv.FormatUint(device, 10), "inode": strconv.FormatUint(inode, 10)}})
	must(t, err)
	return wire.SettingsDocumentChange{Kind: "add", Now: "2026-12-23T00:00:00.000Z", Input: string(raw)}
}

func removal() wire.SettingsDocumentChange {
	return wire.SettingsDocumentChange{Kind: "remove", Now: "2026-12-23T00:00:01.000Z", Input: `{"workspaceId":"` + otherID + `"}`}
}

// reaches requires that the connector serves the first folder, and the other one
// exactly where it is approved.
func (c *connector) reaches(approved bool) {
	c.t.Helper()
	c.discover()
	if got := c.read("status.txt"); got.Text != before {
		c.t.Fatalf("the first folder reads %q", got.Text)
	}
	other := c.target(map[string]any{"workspaceId": otherID, "relativePath": "other.txt"})
	if !approved {
		c.refused("computer.workspace.read", other, "")
		return
	}
	c.ok("computer.workspace.bootstrap", c.target(map[string]any{"workspaceId": otherID, "relativeDirectory": "."}), "")
	other = c.target(map[string]any{"workspaceId": otherID, "relativePath": "other.txt"})
	if got := data[wire.ComputerReadResponse](c.t, "ComputerReadResponse", c.ok("computer.workspace.read", other, "")); got.Text != after {
		c.t.Fatalf("the other folder reads %q", got.Text)
	}
}

// The engine dies while a folder is added or removed: at the first file it
// writes for the change, or as the document is replaced. The next one reads a
// document that is wholly the old or wholly the new one, serves what that
// document says and takes the next change.
func TestAKillDuringAFolderChangeLeavesOneWholeDocument(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"add", "remove"} {
		for _, moment := range []string{"first write", "replaced"} {
			t.Run(kind+" at the "+moment, func(t *testing.T) {
				t.Parallel()
				fx := newFixture(t)
				fx.write(t, "workspace/status.txt", before)
				other := filepath.Dir(fx.write(t, "other/other.txt", after))
				e := fx.start(t)
				e.approve(fx.workspace, "read")
				asked := addition(t, fx, other)
				if kind == "remove" {
					e.ok("computer.settings.document.change", asked, "add-other")
					asked = removal()
				}
				document := filepath.Join(fx.state, "config.json")
				old, err := os.ReadFile(document)
				must(t, err)
				files := fx.files()
				changing := e.start("computer.settings.document.change", asked, "change")
				until(t, "the change at the "+moment, func() bool {
					if moment == "first write" {
						return changed(files, fx.files())
					}
					now, err := os.ReadFile(document)
					return err == nil && !bytes.Equal(now, old)
				})
				e.kill(t)
				answer, answered := e.told(changing)
				saved, err := os.ReadFile(document)
				must(t, err)
				applied := folders(t, saved)[otherID] == (kind == "add")
				if !applied && !bytes.Equal(saved, old) {
					t.Fatalf("neither the old nor the new document: %v was %v\n%s\nwas %s", folders(t, saved), folders(t, old), saved, old)
				}
				if answered && answer.Status == "ok" && !applied {
					t.Fatalf("told as answered and not saved: %s", answer.Data)
				}
				t.Logf("killed with the change applied: %t, answered: %t", applied, answered)
				// A kill inside the replacement leaves its sibling, which cannot be
				// hit on demand: it is planted.
				leftover := filepath.Join(fx.state, ".config.json.00000000-0000-4000-8000-0000000000ee.tmp")
				must(t, os.WriteFile(leftover, []byte("{"), 0600))

				next := fx.start(t)
				_, shown := next.publish("publish-next")
				approved := folders(t, shown)[otherID]
				if approved != folders(t, saved)[otherID] || !folders(t, shown)[workspaceID] {
					t.Fatalf("the next engine shows other folders: %v, saved %v", folders(t, shown), folders(t, saved))
				}
				c := next.connect()
				c.reaches(approved)
				next.close(c, "stop")
				then := removal()
				if !approved {
					then = addition(t, fx, other)
				}
				state, _ := next.document(next.ok("computer.settings.document.change", then, "then"))
				if state.Served != "granted" {
					t.Fatalf("the next change is not served: %s", state.Served)
				}
				if got := next.starts("start", "again"); got != "done" {
					t.Fatal("the start after the next change:", got)
				}
				next.joins().reaches(!approved)
				next.end(t)
			})
		}
	}
}

// creates admits a chat turn of this run.
func (p *page) creates(name string) wire.ChatHandle {
	t := p.e.t
	t.Helper()
	selection := wire.BrowserSelection{Provider: "farol", Alias: "chatgpt", AccountId: "controlled-account", ModelId: "controlled-model", Effort: "low", Mode: "standard"}
	return data[wire.ChatHandle](t, "ChatHandle", p.e.ok("chat.conversation.create", wire.ChatCreate{
		Required: wire.BrowserRequiredControls{Model: true, Effort: true, Mode: true}, SessionId: "session-" + name, Prompt: "What does the status file say?", Selection: selection,
		Resolution: wire.BrowserResolution{RequestedAlias: "chatgpt", RequestedExecutor: "browser", RequestedEffort: "low", RequestedMode: "standard",
			ConfigSHA256: buildID, TranslationId: "configured", Resolved: selection}}, "create-"+name))
}

// prepares takes a chat turn of this run to its prepared page.
func (p *page) prepares(name string) wire.ChatHandle {
	p.e.t.Helper()
	created := p.creates(name)
	prepare := p.e.start("chat.conversation.prepare", wire.ChatDeadline{DeadlineMillis: soon(10 * time.Second)}, "prepare-"+name)
	serve(p, "prepare", func(asked wire.BrowserPrepare) any {
		return wire.BrowserPrepared{Readiness: "ready", Binding: wire.BrowserBinding{ProviderState: "home", Lease: asked.Lease,
			ViewId: "controlled-view", ViewGeneration: asked.Lease.SlotGeneration, DocumentGeneration: asked.Lease.SlotGeneration}}
	})
	p.done(prepare)
	return created
}

// verifies answers the check the engine asks for ahead of a Send.
func (p *page) verifies() {
	p.e.t.Helper()
	serve(p, "verify-send", func(asked wire.BrowserVerifySend) any {
		return wire.BrowserVerified{Verification: wire.BrowserVerification{Binding: asked.Binding, Pinned: asked.Requested, Required: asked.Required,
			Observed: controls(asked.Requested), PreviousUserTurnId: asked.PreviousUserTurnId, PreviousReplyId: asked.PreviousReplyId,
			IntentDigest: asked.IntentDigest, EvidenceId: "proof-" + asked.Binding.Lease.Identity.OperationId}}
	})
}

// asks requires the next command of the page, of this kind, and leaves it
// without an answer.
func (p *page) asks(kind string) {
	p.e.t.Helper()
	if command := p.command(5 * time.Second); command == nil || command.Kind != kind {
		p.e.t.Fatalf("the engine did not ask the page to %s: %+v", kind, command)
	}
}

// answers is one whole turn of this run: sent once and read.
func (p *page) answers(name string) {
	t := p.e.t
	t.Helper()
	turn := p.prepares(name)
	sending := p.e.start("chat.conversation.send", action(turn.HandleId), "send-"+name)
	p.verifies()
	serve(p, "send", func(asked wire.BrowserSend) any {
		return wire.BrowserSent{Binding: asked.Binding, VerificationId: asked.Verification.EvidenceId, Status: "submitted"}
	})
	p.done(sending)
	p.observe(turn.HandleId, "accepted")
	p.observe(turn.HandleId, "answer-delta")
	p.observe(turn.HandleId, "completed")
	result := data[wire.ChatResult](t, "ChatResult", p.e.ok("chat.conversation.result", wire.ChatHandleRequest{HandleId: turn.HandleId}, ""))
	if !result.Complete || result.Text != answered {
		t.Fatalf("the next turn's answer: %+v", result)
	}
}

// The engine dies before the message of a chat turn was asked to be sent, while
// the page checks it, or with the Send asked and not answered. The next one
// sends nothing by itself and nothing of that turn, shows no answer of it, and
// takes a new turn.
func TestAKillAroundAChatSendNeverSendsItAgain(t *testing.T) {
	t.Parallel()
	for name, moment := range map[string]struct {
		sends int
		reach func(*page, string)
	}{
		"after the page was prepared": {0, func(*page, string) {}},
		"while the page checks the Send": {0, func(p *page, handle string) {
			p.e.start("chat.conversation.send", action(handle), "send-first")
			p.asks("verify-send")
		}},
		"with the Send asked": {1, func(p *page, handle string) {
			p.e.start("chat.conversation.send", action(handle), "send-first")
			p.verifies()
			p.asks("send")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fx := newFixture(t)
			e := fx.start(t)
			p := &page{e: e}
			turn := p.prepares("first")
			moment.reach(p, turn.HandleId)
			if p.sends != moment.sends {
				t.Fatalf("%d sends before the kill", p.sends)
			}
			e.kill(t)

			next := &page{e: fx.start(t)}
			next.idle()
			next.sendsNothing(turn.HandleId, "send-after-restart")
			// Nothing of the turn is told either: it has no state and no answer here.
			named := wire.ChatHandleRequest{HandleId: turn.HandleId}
			for _, method := range []string{"submission", "state", "result"} {
				next.e.refused("chat.conversation."+method, named, "")
			}
			history := data[wire.ChatHistoryPage](t, "ChatHistoryPage", next.e.ok("chat.history.list", wire.ChatHistoryListRequest{}, ""))
			if len(history.Entries) != 0 {
				t.Fatalf("an answer is kept of a turn that had none: %+v", history)
			}
			next.answers("second")
			next.idle()
			if p.sends != moment.sends || next.sends != 1 {
				t.Fatalf("%d sends of the first turn, %d of the next run", p.sends, next.sends)
			}
			next.e.end(t)
		})
	}
}

// The engine dies with the one Send of a connection check authorized and not
// reported. The next one authorizes no Send of that check and tells it as
// verified nowhere; a new check, asked by the owner, is sent and confirmed.
func TestAKillDuringAConnectionCheckNeverSendsItAgain(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	e := fx.start(t)
	e.approve(fx.workspace, "read")
	c := e.connect()
	now := e.app("select-app", c.opened.Endpoint.Binding.ConnectorGeneration)
	if sent := e.armed(attempt, now.selection()); !sent.SendAuthorized {
		t.Fatalf("dispatch: %+v", sent)
	}
	e.kill(t)

	next, joined := again(t, fx)
	advance := func(id, stage, operation string) wire.Outcome {
		t.Helper()
		return next.call("computer.check.advance", wire.ComputerCheckAdvanceRequest{OperationId: id, Stage: stage}, operation)
	}
	unsent := func(operation string) {
		t.Helper()
		if got := advance(attempt, "dispatch", operation); got.Status == "ok" {
			t.Fatalf("the Send of the killed check was authorized again: %s", got.Data)
		}
	}
	unsent("dispatch-again")
	if got := advance(attempt, "confirm", "confirm-old"); got.Status == "ok" {
		t.Fatalf("the killed check was confirmed: %s", got.Data)
	}
	observe := wire.ComputerCheckObserveRequest{OperationId: attempt}
	if seen := data[wire.ComputerCheckObserveResponse](t, "ComputerCheckObserveResponse",
		next.ok("computer.check.observe", observe, "")); seen.Phase == "verified" {
		t.Fatalf("observed: %+v", seen)
	}

	const second = "00000000-0000-4000-8000-0000000000d2"
	fresh := next.app("select-app-again", joined.opened.Endpoint.Binding.ConnectorGeneration)
	selection := fresh.selection()
	selection.OperationId = second
	if sent := next.armed(second, selection); !sent.SendAuthorized {
		t.Fatalf("the new check: %+v", sent)
	}
	unsent("dispatch-beside")
	if got := advance(second, "sent", "sent"); got.Status != "ok" {
		t.Fatalf("sent: %s %s", got.Status, value(got.Code))
	}
	joined.ok("computer.connector.verify", wire.ComputerConnectorVerify{Challenge: fresh.Connectors.SecureMcp.Challenge.Value,
		WorkspaceId: workspaceID, CallId: joined.callID()}, "")
	done := data[wire.ComputerCheckAdvanceResponse](t, "ComputerCheckAdvanceResponse", advance(second, "confirm", "confirm"))
	if done.Phase != "verified" {
		t.Fatalf("confirm: %+v", done)
	}
	unsent("dispatch-after")
	next.end(t)
}

// armed claims, prepares and arms one connection check, which authorizes its one
// Send.
func (e *engine) armed(id string, selection wire.ComputerCheckPrepareRequest) wire.ComputerCheckAdvanceResponse {
	e.t.Helper()
	e.ok("computer.check.claim", wire.ComputerCheckClaimRequest{OperationId: id, Fingerprint: digest("check")}, id)
	e.ok("computer.check.prepare", selection, "prepare-"+id)
	return data[wire.ComputerCheckAdvanceResponse](e.t, "ComputerCheckAdvanceResponse",
		e.ok("computer.check.advance", wire.ComputerCheckAdvanceRequest{OperationId: id, Stage: "dispatch"}, "dispatch-"+id))
}

// received is a new request of the page on the thread, taken to its one pressed
// Send.
func (e *engine) received(name string) (wire.ChatRouteReceive, wire.ChatRouteReceived, string) {
	e.t.Helper()
	request := asked()
	request.Key = digest(name)
	got := route[wire.ChatRouteReceived](e, "receive", "ChatRouteReceived", request, "receive-"+name)
	route[wire.Empty](e, "admit", "Empty", intent(got.Turn), "admit-"+name)
	begun := route[wire.ChatRouteBegun](e, "begin", "ChatRouteBegun", wire.ChatRouteTurn{Turn: got.Turn}, "begin-"+name)
	route[wire.ChatRouteStarted](e, "start", "ChatRouteStarted", wire.ChatRouteTurn{Turn: got.Turn}, "start-"+name)
	granted := route[wire.ChatRouteGranted](e, "grant", "ChatRouteGranted", wire.ChatRouteGrant{Turn: got.Turn, Epoch: begun.Epoch}, "grant-"+name)
	if granted.Permit != "granted" {
		e.t.Fatalf("permit: %s", granted.Permit)
	}
	route[wire.ChatRouteReported](e, "report", "ChatRouteReported", wire.ChatRouteReport{Turn: got.Turn, Epoch: begun.Epoch, Grant: granted.Grant, Activation: "pressed"}, "report-"+name)
	return request, got, begun.Epoch
}

// completes is the tool call of a routed turn, its output and the turn's end.
func (e *engine) completes(request wire.ChatRouteReceive, got wire.ChatRouteReceived) {
	e.t.Helper()
	call := route[wire.ChatRouteCalled](e, "call", "ChatRouteCalled", wire.ChatRouteCall{Turn: got.Turn, Request: "tool-2", Digest: digest("call")}, "call-next")
	route[wire.Empty](e, "finish", "Empty", wire.ChatRouteRound{Turn: got.Turn, Round: got.Round}, "finish-next")
	output := digest("output")
	route[wire.ChatRouteOutput](e, "output", "ChatRouteOutput", wire.ChatRouteReplay{Turn: got.Turn, Key: request.Key, Binding: request.Binding,
		Calls:   []wire.ChatRouteEcho{{Id: call.CallId, Digest: &[]string{digest("call")}[0]}},
		Outputs: []wire.ChatRouteEcho{{Id: call.CallId, Digest: &output}}}, "output-next")
	route[wire.Empty](e, "deliver", "Empty", wire.ChatRouteDeliver{Turn: got.Turn, Answer: true}, "deliver-next")
	settled := route[wire.ChatRouteSettled](e, "settle", "ChatRouteSettled", wire.ChatRouteSettle{Turn: got.Turn, Page: "completed", Matches: true}, "settle-next")
	if settled.Host != "completed" {
		e.t.Fatalf("settled: %+v", settled)
	}
}

// The engine dies while a routed turn waits for the result of its tool call. The
// next one takes neither the turn's request nor its result again, ends its task
// as unknown and takes a new turn.
func TestAKillWhileARoutedTurnWaitsForItsToolSendsNothingAgain(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	e := fx.start(t)
	e.approve(fx.workspace, "read")
	e.ok("task.registry.open", wire.Empty{}, "open-tasks")
	got, _ := e.sentTurn()
	call := route[wire.ChatRouteCalled](e, "call", "ChatRouteCalled", wire.ChatRouteCall{Turn: got.Turn, Request: "tool-1", Digest: digest("call")}, "call")
	route[wire.Empty](e, "finish", "Empty", wire.ChatRouteRound{Turn: got.Turn, Round: got.Round}, "finish")
	e.kill(t)

	next := fx.start(t)
	next.ok("task.registry.open", wire.Empty{}, "open-tasks-again")
	if task := next.tasks()[thread]; task.TurnInFlight || task.Lifecycle != "outcome_unknown" {
		t.Fatalf("the task of the turn under way: %+v", task)
	}
	next.resent("admit-again")
	output := digest("late output")
	next.refused("chat.route.output", wire.ChatRouteReplay{Turn: got.Turn, Key: asked().Key, Binding: asked().Binding,
		Calls:   []wire.ChatRouteEcho{{Id: call.CallId, Digest: &[]string{digest("call")}[0]}},
		Outputs: []wire.ChatRouteEcho{{Id: call.CallId, Digest: &output}}}, "late-output")
	request, turn, _ := next.received("new-question")
	next.completes(request, turn)
	if task := next.tasks()[thread]; task.TurnInFlight || task.Lifecycle != "idle" {
		t.Fatalf("the task after the new turn: %+v", task)
	}
	next.resent("admit-after-new-turn")
}
