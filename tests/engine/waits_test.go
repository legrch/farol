//go:build darwin || linux

// The desktop closes its pipe while requests wait: the reads it keeps open, an
// answer the core awaits of it, a question its owner has not answered, a start
// whose client is not ready. The engine does not wait them out. What it waits for
// on purpose, an effect under way, it waits for within its bound.
package engine

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// leavingBound is what an open request may add to the engine's end. The stop of
// a running client is in it: 500 ms of grace before the client is killed.
const leavingBound = 2 * time.Second

// goes ends the desktop's pipe and requires that the engine leaves within the
// bound. A desktop that crashed closes both ends, so that an answer finds its
// end closed before the engine reads the end of the requests.
func (e *engine) goes(crashed bool, within time.Duration) time.Duration {
	t := e.t
	t.Helper()
	e.ended = true
	if crashed {
		must(t, e.output.Close())
	}
	began := time.Now()
	if crashed {
		e.peer.start("core.status", wire.Empty{}, "")
	}
	must(t, e.input.Close())
	select {
	case <-e.exited:
	case <-time.After(within + answerBound):
		t.Fatal("the engine did not leave")
	}
	took := time.Since(began)
	t.Logf("the engine left %s after its pipe closed with %v", took, e.exit)
	want := 0
	if crashed {
		want = 1
	}
	if status := e.command.ProcessState.Sys().(syscall.WaitStatus); status.Signaled() || status.ExitStatus() != want {
		t.Errorf("the engine ended with %v: %s", e.exit, e.stderr)
	}
	if took > within {
		t.Errorf("the engine left after %s", took)
	}
	return took
}

// idle requires that a later engine has sent the client nothing by itself.
func (e *engine) idle(client tunnel, runs int) {
	t := e.t
	t.Helper()
	e.publish("publish-next")
	e.push(client, false)
	if ran, seen := e.fx.runs(t), e.connection(); len(ran) != runs || seen.Running || seen.Starting || seen.Unresolved {
		t.Fatalf("the client ran %d times, then %+v", len(ran), seen)
	}
}

// A desktop that crashed closes both ends. This test runs beside no other: a
// process that one starts holds, until it runs its program, a copy of the
// answers' end, and an answer written meanwhile would find a reader.
func TestAPipeClosedUnderTheDesktopsOpenReadsEndsTheEngine(t *testing.T) {
	for name, crashed := range map[string]bool{"closed": false, "crashed": true} {
		t.Run(name, func(t *testing.T) {
			fx, e, client := serving(t)
			address := fx.runs(t)[0]
			c := e.joins()
			e.ok("task.registry.open", wire.Empty{}, "open-tasks")
			state := data[wire.SettingsDocumentState](t, "SettingsDocumentState", e.ok("computer.settings.document.next",
				wire.SettingsDocumentNext{After: "0", DeadlineMillis: soon(time.Second)}, ""))
			seen := e.connection()

			ports := wire.ReleaseUpdatePorts{ReadAutomatic: true, WriteAutomatic: true, ReadOnQuit: true, WriteOnQuit: true, Notice: true,
				NoticeSeen: true, FailureResolved: true, PrepareLocal: true, ApplyOnQuit: true}
			e.start("release.update.open", wire.ReleaseUpdateOpen{Ports: ports, DeadlineMillis: soon(14 * time.Second)}, "open-update")
			// The updater asks the desktop, which never answers.
			e.ok("release.update.next", wire.ReleaseUpdateNext{DeadlineMillis: soon(14 * time.Second)}, "")

			yes := true
			e.start("chat.browser.next", wire.BrowserNext{DeadlineMillis: soon(14 * time.Second)}, "")
			e.start("chat.session.next", wire.Empty{}, "")
			e.start("chat.route.next", wire.Empty{}, "")
			e.start("computer.connector.observe", wire.ComputerConnectorObserve{After: seen.Sequence, DeadlineMillis: soon(14 * time.Second)}, "")
			e.start("computer.settings.document.next", wire.SettingsDocumentNext{After: state.Sequence, DeadlineMillis: soon(14 * time.Second)}, "")
			e.start("computer.tunnel.observe", wire.ComputerTunnelObserve{Next: &yes}, "")
			c.start("computer.member.observe", wire.Empty{}, "")
			e.ok("core.status", wire.Empty{}, "")

			e.goes(crashed, leavingBound)
			gone(t, address)
			next := fx.start(t)
			next.idle(client, 1)
			next.end(t)
		})
	}
}

// The check's message is authorized and the core waits to hear of it: no answer
// can come, and the next engine never authorizes that Send again.
func TestAPipeClosedDuringAConnectionCheckNeverSendsItAgain(t *testing.T) {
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
	c.start("computer.member.observe", wire.Empty{}, "")
	e.goes(false, leavingBound)
	gone(t, address)

	next, joined := again(t, fx)
	next.checksAnew(joined)
	next.end(t)
}

// The owner is asked which file to edit, or to confirm the edit: no request is
// held open for it, the file is as it was and the question does not survive.
func TestAPipeClosedWhileTheOwnerIsAskedAboutAFileEndsTheEngine(t *testing.T) {
	t.Parallel()
	for name, confirming := range map[string]bool{"which file": false, "to confirm the edit": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fx := newFixture(t)
			file := fx.write(t, "workspace/status.txt", before)
			e := fx.start(t)
			e.approve(fx.workspace, "write")
			e.authority("verify-folder", wire.ComputerAuthorityChange{Command: `{"kind":"computer.verify-workspace","workspaceId":"` + fx.folder + `"}`,
				Verify: &wire.ComputerAuthorityVerify{WorkspaceId: fx.folder}})
			asked := wire.FolderPrepareRequest{WorkspaceId: fx.folder}
			if got := data[wire.FolderPreviewAnswer](t, "FolderPreviewAnswer", e.ok("computer.folder.prepare", asked, "prepare")); got.Status != "done" {
				t.Fatalf("prepare: %s %s", got.Status, value(got.Code))
			}
			chosen := wire.FolderPreviewRequest{WorkspaceId: fx.folder, Answer: "chosen", Path: &file}
			preview := ""
			if confirming {
				got := data[wire.FolderPreviewAnswer](t, "FolderPreviewAnswer", e.ok("computer.folder.preview", chosen, "preview"))
				if got.Preview == nil {
					t.Fatalf("preview: %s %s", got.Status, value(got.Code))
				}
				preview = got.Preview.OperationId
			}
			e.goes(false, leavingBound)
			content(t, file, before)

			next := fx.start(t)
			next.publish("publish-next")
			next.push(fx.standIn(t), false)
			if confirming {
				got := data[wire.FolderMutationAnswer](t, "FolderMutationAnswer", next.ok("computer.folder.apply",
					wire.FolderApplyRequest{OperationId: preview, OldText: "draft", NewText: "published", DeadlineMillis: soon(10 * time.Second)}, "apply"))
				if got.Status != "refused" {
					t.Fatalf("the edit that was not confirmed: %s %s", got.Status, value(got.Code))
				}
			} else if got := data[wire.FolderPreviewAnswer](t, "FolderPreviewAnswer", next.ok("computer.folder.preview", chosen, "preview-next")); got.Status != "refused" {
				t.Fatalf("the choice of a question that was not asked: %s %s", got.Status, value(got.Code))
			}
			content(t, file, before)
			next.end(t)
		})
	}
}

// A start waits for its client to be ready, or for a command of it that only
// reads: what it is, asked of a shipped client that differs from the saved one,
// or its doctor. The pipe's end ends the wait: the client is stopped and the next engine
// starts nothing by itself.
func TestAPipeClosedDuringAStartDoesNotWaitForTheClient(t *testing.T) {
	t.Parallel()
	for name, moment := range map[string]struct {
		file, holds string
		runs        int
	}{
		"before the client reports":         {file: holdName, runs: 1},
		"reported and not ready":            {file: unreadyName, runs: 1},
		"while the client checks a profile": {file: commandName, holds: "doctor"},
		"while a shipped client is asked":   {file: commandName, holds: "--version"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fx := newFixture(t)
			client := fx.standIn(t)
			e := fx.start(t)
			e.approve(fx.workspace, "read")
			e.push(client, false)
			e.choose(client)
			// The client is asked what it is without a HOME: it notes and is
			// held in its own directory.
			at, shipped := "home", moment.holds == "--version"
			if shipped {
				other := fx.copies(t, "shipped")
				e.push(other, false)
				at = "shipped"
			}
			held := fx.write(t, filepath.Join(at, moment.file), moment.holds)
			e.start("computer.connector.connect", saved, "connect")
			address := ""
			switch {
			case shipped:
				until(t, "the question to the shipped client", func() bool {
					raw, _ := os.ReadFile(filepath.Join(fx.root, at, "tunnel-client.log"))
					return strings.HasPrefix(string(raw), "--version")
				})
			case moment.holds != "":
				fx.asks(t, moment.holds, 1)
			case moment.file == holdName:
				address = fx.begun(t, 1)
			default:
				address = fx.begun(t, 1)
				health := fx.healthFile(t)
				until(t, "the client's report", func() bool {
					_, err := os.Lstat(health)
					return err == nil
				})
			}
			e.goes(false, leavingBound)
			if address != "" {
				gone(t, address)
			}
			must(t, os.Remove(held))

			next := fx.start(t)
			next.idle(client, moment.runs)
			next.end(t)
		})
	}
}

// The start the launch runs by itself is in no request of the desktop: the
// pipe's end ends its waits too.
func TestAPipeClosedDuringTheLaunchsOwnStartDoesNotWaitForTheClient(t *testing.T) {
	t.Parallel()
	for name, moment := range map[string]struct {
		file, holds string
		runs        int
	}{
		"before the client reports":         {file: holdName, runs: 2},
		"while the client checks a profile": {file: commandName, holds: "doctor", runs: 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fx := newFixture(t)
			client := fx.standIn(t)
			e := fx.start(t)
			e.push(client, false)
			e.choose(client)
			e.publish("publish")
			e.connects("connect")
			e.quits(client)

			next := fx.start(t)
			next.publish("publish-next")
			next.push(client, false)
			held := fx.write(t, filepath.Join("home", moment.file), moment.holds)
			checked := data[wire.FolderWithdrawAnswer](t, "FolderWithdrawAnswer", next.ok("computer.folder.withdraw", wire.Empty{}, "check"))
			next.start("computer.resume.signal", wire.ComputerResumeSignal{Kind: "launch", Launch: &wire.ComputerResumeLaunch{
				Environment: "installed", BuildEnvironment: "installed", PreviousRunClean: true, Settled: checked.Settled}}, "launch")
			address := ""
			if moment.holds != "" {
				// The first run's connect asked the same command once.
				fx.asks(t, moment.holds, 2)
			} else {
				address = fx.begun(t, 2)
			}
			next.goes(false, leavingBound)
			if address != "" {
				gone(t, address)
			}
			must(t, os.Remove(held))

			last := fx.start(t)
			last.idle(client, moment.runs)
			last.end(t)
		})
	}
}

// The write of the client's profile is an effect under way: the engine waits for
// it up to the 15 s it has, and says that its stop is not confirmed.
func TestAPipeClosedDuringTheWriteOfAProfileWaitsForItsBound(t *testing.T) {
	t.Parallel()
	const written = 15 * time.Second
	fx := newFixture(t)
	client := fx.standIn(t)
	e := fx.start(t)
	e.approve(fx.workspace, "read")
	e.push(client, false)
	e.choose(client)
	held := fx.write(t, filepath.Join("home", commandName), "init")
	e.start("computer.connector.connect", saved, "connect")
	fx.asks(t, "init", 1)

	e.ended = true
	began := time.Now()
	must(t, e.input.Close())
	select {
	case <-e.exited:
	case <-time.After(written + answerBound):
		t.Fatal("the engine did not leave")
	}
	took := time.Since(began)
	t.Logf("the engine left %s after its pipe closed with %v", took, e.exit)
	if took < written-time.Second || took > written+time.Second+leavingBound {
		t.Errorf("the write was waited for %s", took)
	}
	if e.command.ProcessState.ExitCode() != 1 || !strings.Contains(e.stderr.String(), "CONNECTOR_STOP_UNCONFIRMED") {
		t.Errorf("the engine ended with %v: %s", e.exit, e.stderr)
	}
	must(t, os.Remove(held))

	next := fx.start(t)
	next.idle(client, 0)
	next.end(t)
}

// A stop under way is finished: a client that ignores its end is killed.
func TestAPipeClosedDuringAStopFinishesIt(t *testing.T) {
	t.Parallel()
	const grace = 500 * time.Millisecond
	fx := newFixture(t)
	client := fx.standIn(t)
	e := fx.start(t)
	e.push(client, false)
	e.choose(client)
	e.publish("publish")
	fx.write(t, filepath.Join("home", deafName), "")
	e.connects("connect")
	address := fx.runs(t)[0]
	deadline := soon(8 * time.Second)
	e.start("computer.connector.stop", wire.ComputerConnectorStop{Kind: "owner", DeadlineMillis: &deadline}, "stop")
	if took := e.goes(false, leavingBound); took < grace {
		t.Errorf("the client was not given its grace: %s", took)
	}
	gone(t, address)

	next := fx.start(t)
	next.idle(client, 1)
	next.end(t)
}

// A change that stops the connector waits for its members, which hear of the stop
// on their own socket and not on the desktop's pipe. One that leaves ends the
// wait; one that stays is waited for 5 s, and the stop stays unconfirmed.
func TestAPipeClosedWhileAChangeWaitsForAMember(t *testing.T) {
	t.Parallel()
	const patience = 5 * time.Second
	for name, leaves := range map[string]bool{"that leaves": true, "that stays": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fx, e, client := serving(t)
			address := fx.runs(t)[0]
			c := e.joins()
			e.start("computer.authority.change", fx.takeAway(), "take-away")
			// The member is told to stop: the change is under way.
			observed := data[wire.ComputerMemberState](t, "ComputerMemberState", c.ok("computer.member.observe", wire.Empty{}, ""))
			if !observed.Stopping {
				t.Fatalf("observed: %+v", observed)
			}
			// The member that stays leaves the change unapplied, and its Stop
			// binds only the engine that wrote it: the next serves what is saved.
			served := "granted"
			if leaves {
				served = "empty"
				e.ended = true
				began := time.Now()
				must(t, e.input.Close())
				c.start("computer.member.leave", wire.ComputerMemberLeave{}, "")
				select {
				case <-e.exited:
				case <-time.After(answerBound):
					t.Fatal("the engine did not leave")
				}
				if took := time.Since(began); e.exit != nil || took > leavingBound {
					t.Errorf("the engine left after %s with %v: %s", took, e.exit, e.stderr)
				}
			} else if took := e.goes(false, patience+leavingBound); took < patience-time.Second {
				t.Errorf("the member was waited for %s", took)
			}
			gone(t, address)

			next := fx.start(t)
			got := data[wire.SettingsDocumentAnswer](t, "SettingsDocumentAnswer", next.call("computer.settings.document.publish", wire.Empty{}, "publish-next"))
			if got.State.Served != served {
				t.Fatalf("after the change the folders are served as %s: %s %s", got.State.Served, got.Status, value(got.Code))
			}
			next.push(client, false)
			if ran := fx.runs(t); len(ran) != 1 || next.connection().Running {
				t.Fatalf("the client ran %d times", len(ran))
			}
			next.end(t)
		})
	}
}

// The compaction of a chat asked the desktop to submit and waits to hear of it.
// The next engine tells the outcome as unknown and asks no second submit.
func TestAPipeClosedWhileACompactionWaitsForTheDesktopNeverSubmitsAgain(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	compact := func(e *engine, operation string) wire.ChatSessionNext {
		e.ok("task.registry.open", wire.Empty{}, "open-tasks-"+operation)
		e.ok("chat.session.open", wire.ChatSessionOwner{Owner: ownerID, Profile: "profile"}, "open-context")
		history := []byte(`[{"type":"message","role":"user","content":[{"type":"input_text","text":"hello"}]},` +
			`{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hi"}]}]`)
		sum := sha256.Sum256(history)
		upload := data[wire.ChatSessionUpload](t, "ChatSessionUpload", e.ok("chat.session.source.open",
			wire.ChatSessionSource{Key: thread, Length: uint32(len(history)), Sha256: hex.EncodeToString(sum[:])}, operation+"-source"))
		e.ok("chat.session.source.part", wire.ChatSessionPart{Upload: upload.Upload, Index: 0, Data: base64.StdEncoding.EncodeToString(history)}, operation+"-part")
		e.ok("chat.session.compact", wire.ChatSessionCompact{Thread: thread, Turn: "turn", Model: "farol/chatgpt", Boundary: "boundary",
			Variant: "streamed_compaction_item", Upload: upload.Upload}, operation)
		// The desktop answers up to the submit, which it takes and leaves.
		yes, current := true, "https://chatgpt.com/c/1"
		for range 16 {
			got := data[wire.ChatSessionNext](t, "ChatSessionNext", e.ok("chat.session.next", wire.Empty{}, ""))
			if got.Done != nil || got.Ask != nil && got.Ask.Kind == "submit" {
				return got
			}
			if got.Ask == nil {
				continue
			}
			answer := wire.ChatSessionAnswer{Ask: got.Ask.Ask}
			switch got.Ask.Kind {
			case "open":
				answer.Found, answer.Current = &yes, &current
			case "reset":
				answer.Reset = &yes
			}
			e.ok("chat.session.answer", answer, "answer-"+got.Ask.Ask)
		}
		t.Fatal("neither done nor asked to submit")
		return wire.ChatSessionNext{}
	}

	e := fx.start(t)
	asked := compact(e, "compact")
	if asked.Ask == nil {
		t.Fatalf("no submit was asked: %+v", asked.Done)
	}
	user := "user-1"
	current := "https://chatgpt.com/c/1"
	e.ok("chat.session.note", wire.ChatSessionNote{Ask: asked.Ask.Ask, UserId: &user, Url: &current}, "note")
	e.goes(false, leavingBound)

	next := fx.start(t)
	got := compact(next, "compact-again")
	if got.Done == nil || got.Done.Compacted == nil || value(got.Done.Compacted.Code) != "FAROL_COMPACTION_SUMMARY_OUTCOME_UNKNOWN" {
		t.Fatalf("the same compaction once more: %+v %+v", got.Ask, got.Done)
	}
	next.end(t)
}

// The route asked the desktop to stop an answer and waits to hear of it.
func TestAPipeClosedWhileTheRouteWaitsForAStopIsNeverSentAgain(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	e := fx.start(t)
	e.approve(fx.workspace, "read")
	e.ok("task.registry.open", wire.Empty{}, "open-tasks")
	_, epoch := e.sentTurn()
	e.start("chat.route.cancel", wire.ChatRouteCancel{Thread: thread, Epoch: epoch}, "cancel")
	for asked := false; !asked; {
		asked = data[wire.ChatRouteNext](t, "ChatRouteNext", e.ok("chat.route.next", wire.Empty{}, "")).Stop != nil
	}
	e.goes(false, leavingBound)

	next := fx.start(t)
	next.ok("task.registry.open", wire.Empty{}, "open-tasks-again")
	if task := next.tasks()[thread]; task.TurnInFlight || task.Lifecycle != "outcome_unknown" {
		t.Errorf("the thread's task after the pipe closed: %+v", task)
	}
	next.resent("admit-after")
	next.end(t)
}

// asks waits for the client to have run one command that many times.
func (fx *fixture) asks(t *testing.T, command string, times int) {
	t.Helper()
	until(t, "the client's "+command, func() bool {
		raw, _ := os.ReadFile(filepath.Join(fx.home, "tunnel-client.log"))
		return strings.Count("\n"+string(raw), "\n"+command+" ") >= times
	})
}
