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

// folders are the folders the saved document approves: each root and the name
// the engine gave it.
func folders(t *testing.T, document []byte) map[string]string {
	t.Helper()
	var held struct {
		Computer struct {
			Workspaces []struct{ WorkspaceId, Root string }
		}
	}
	if err := json.Unmarshal(document, &held); err != nil {
		t.Fatalf("the document is torn: %v: %q", err, document)
	}
	approved := map[string]string{}
	for _, workspace := range held.Computer.Workspaces {
		approved[workspace.Root] = workspace.WorkspaceId
	}
	return approved
}

// addition approves one more folder, through the authority as approve does.
func addition(t *testing.T, folder string) wire.ComputerAuthorityChange {
	t.Helper()
	device, inode := identity(t, folder)
	root, label, access := folder, "Other", "read"
	return wire.ComputerAuthorityChange{Command: `{"kind":"computer.add-workspace"}`,
		Add: &wire.ComputerAuthorityAdd{Access: &access, Picked: &wire.FolderPicked{Answer: "chosen", Root: &root, Label: &label,
			Identity: &wire.FolderRootIdentity{Device: strconv.FormatUint(device, 10), Inode: strconv.FormatUint(inode, 10)}}}}
}

// removal takes the folder of that name away, as takeAway does the first one.
func removal(id string) wire.ComputerAuthorityChange {
	return (&fixture{folder: id}).takeAway()
}

// reaches requires that the connector serves the first folder, and a second one
// exactly where approved says so. other is the second folder's name, empty when
// it never had one.
func (c *connector) reaches(other string, approved bool) {
	c.t.Helper()
	c.discover()
	if got := c.read("status.txt"); got.Text != before {
		c.t.Fatalf("the first folder reads %q", got.Text)
	}
	catalogue := data[wire.ComputerCatalogueResponse](c.t, "ComputerCatalogueResponse",
		c.ok("computer.workspace.catalogue", c.target(nil), ""))
	var listed []json.RawMessage
	must(c.t, json.Unmarshal(catalogue.Workspaces, &listed))
	if wanted := map[bool]int{false: 1, true: 2}[approved]; len(listed) != wanted {
		c.t.Fatalf("the connector lists %d folders, wanted %d: %s", len(listed), wanted, catalogue.Workspaces)
	}
	if other == "" {
		return
	}
	request := func() map[string]any {
		return c.target(map[string]any{"workspaceId": other, "relativePath": "other.txt"})
	}
	if !approved {
		c.refused("computer.workspace.read", request(), "")
		return
	}
	c.ok("computer.workspace.bootstrap", c.target(map[string]any{"workspaceId": other, "relativeDirectory": "."}), "")
	if got := data[wire.ComputerReadResponse](c.t, "ComputerReadResponse", c.ok("computer.workspace.read", request(), "")); got.Text != after {
		c.t.Fatalf("the other folder reads %q", got.Text)
	}
}

// The engine dies while a folder is added or removed: at the first file it
// writes for the change, or as the document is replaced. The next one reads a
// document that is wholly the old or wholly the new one, publishes and serves
// what that document says and takes the next change. A removal that was not saved
// it withholds first, until the owner keeps the saved settings.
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
				asked, id := addition(t, other), ""
				if kind == "remove" {
					id = value(e.authority("add-other", asked).WorkspaceId)
					asked = removal(id)
				}
				document := filepath.Join(fx.state, "config.json")
				old, err := os.ReadFile(document)
				must(t, err)
				files := fx.files()
				changing := e.start("computer.authority.change", asked, "change")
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
				applied := (folders(t, saved)[other] != "") == (kind == "add")
				if !applied && !bytes.Equal(saved, old) {
					t.Fatalf("neither the old nor the new document: %v was %v\n%s\nwas %s", folders(t, saved), folders(t, old), saved, old)
				}
				done := answered && answer.Status == "ok" && e.changed(answer).Status == "done"
				if done && !applied {
					t.Fatalf("told as done and not saved: %s", answer.Data)
				}
				t.Logf("killed with the change applied: %t, told as done: %t", applied, done)
				// A kill inside the replacement leaves its sibling, which cannot be
				// hit on demand: it is planted.
				leftovers := []string{filepath.Join(fx.state, ".config.json.00000000-0000-4000-8000-0000000000ee.tmp"),
					filepath.Join(fx.state, ".resume-held.00000000-0000-4000-8000-0000000000ee.tmp")}
				for _, leftover := range leftovers {
					must(t, os.WriteFile(leftover, []byte("{"), 0600))
				}

				next := fx.start(t)
				state, shown := next.publishesNext(kind == "remove" && !applied)
				for _, leftover := range leftovers {
					if _, err := os.Lstat(leftover); !os.IsNotExist(err) {
						t.Fatalf("the start left %s: %v", filepath.Base(leftover), err)
					}
				}
				held := folders(t, shown)
				if state.Served != "granted" || held[other] != folders(t, saved)[other] || held[fx.workspace] != fx.folder {
					t.Fatalf("the next engine shows %s %v, saved %v", state.Served, held, folders(t, saved))
				}
				if held[other] != "" {
					id = held[other]
				}
				c := next.connect()
				c.reaches(id, held[other] != "")
				next.close(c, "stop")
				then := removal(held[other])
				if held[other] == "" {
					then = addition(t, other)
				}
				made := next.authority("then", then)
				if made.State.Served != "granted" || made.State.Publication == nil {
					t.Fatalf("the next change is not served: %s", made.State.Served)
				}
				if held[other] == "" {
					id = value(made.WorkspaceId)
				}
				if got := next.starts("start", "again"); got != "done" {
					t.Fatal("the start after the next change:", got)
				}
				next.joins().reaches(id, held[other] == "")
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

// prepares answers the request for a page, with which a dispatch begins.
func (p *page) prepares() {
	p.e.t.Helper()
	serve(p, "prepare", func(asked wire.BrowserPrepare) any {
		return wire.BrowserPrepared{Readiness: "ready", Binding: wire.BrowserBinding{ProviderState: "home", Lease: asked.Lease,
			ViewId: "controlled-view", ViewGeneration: asked.Lease.SlotGeneration, DocumentGeneration: asked.Lease.SlotGeneration}}
	})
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
func (p *page) answers() {
	t := p.e.t
	t.Helper()
	turn := p.turn("submitted")
	p.observe(turn.HandleId, "accepted")
	p.observe(turn.HandleId, "answer-delta")
	p.observe(turn.HandleId, "completed")
	result := data[wire.ChatResult](t, "ChatResult", p.e.ok("chat.conversation.result", wire.ChatHandleRequest{HandleId: turn.HandleId}, ""))
	if !result.Complete || result.Text != answered {
		t.Fatalf("the next turn's answer: %+v", result)
	}
}

// The engine dies with a chat turn queued, while the page prepares it, while the
// page checks its Send, or with the Send asked and not answered. The next one
// sends nothing by itself and nothing of that turn, shows no answer of it, and
// takes a new turn.
func TestAKillAroundAChatSendNeverSendsItAgain(t *testing.T) {
	t.Parallel()
	for name, moment := range map[string]struct {
		sends int
		reach func(*page, string)
	}{
		"queued and not dispatched": {0, func(*page, string) {}},
		"while the page prepares it": {0, func(p *page, handle string) {
			p.dispatch(handle, "send-first")
			p.asks("prepare")
		}},
		"while the page checks the Send": {0, func(p *page, handle string) {
			p.dispatch(handle, "send-first")
			p.prepares()
			p.asks("verify-send")
		}},
		"with the Send asked": {1, func(p *page, handle string) {
			p.dispatch(handle, "send-first")
			p.prepares()
			p.verifies()
			p.asks("send")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fx := newFixture(t)
			e := fx.start(t)
			p := &page{e: e}
			turn := p.creates("first")
			moment.reach(p, turn.HandleId)
			if p.sends != moment.sends {
				t.Fatalf("%d sends before the kill", p.sends)
			}
			e.kill(t)

			next := &page{e: fx.start(t)}
			next.idle()
			next.forgets(turn.HandleId, "send-after-restart")
			// Nothing of the turn is told either: it has no state and no answer here.
			named := wire.ChatHandleRequest{HandleId: turn.HandleId}
			for _, method := range []string{"submission", "state", "result"} {
				next.e.refused("chat.conversation."+method, named, "")
			}
			history := data[wire.ChatHistoryPage](t, "ChatHistoryPage", next.e.ok("chat.history.list", wire.ChatHistoryListRequest{}, ""))
			if len(history.Entries) != 0 {
				t.Fatalf("an answer is kept of a turn that had none: %+v", history)
			}
			next.answers()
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
	next.checksAnew(joined)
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
	if reported := route[wire.ChatRouteReported](e, "report", "ChatRouteReported", wire.ChatRouteReport{Turn: got.Turn, Epoch: begun.Epoch, Grant: granted.Grant, Activation: "pressed"}, "report-"+name); !reported.Accepted {
		e.t.Fatal("the pressed Send was not accepted")
	}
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
