//go:build linux

// The engine is useful with no desktop application on Linux: the built binary
// starts from a temporary profile, tells its status, serves reads and searches
// in a granted folder over computer.sock, gives nothing of it after the revoke,
// stops and starts again. The test speaks the engine's pipe in the desktop's
// place, gives the owner's consent itself and runs itself as the tunnel client.
//
// Not proven here: a real tunnel to a provider, an installable package, macOS.
// The MCP adapter is not run either: the published tool set is the method set
// that computer.sock itself names, not the MCP tools built over it.
package engine

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestTheEngineIsUsefulWithoutTheDesktop(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	const notes, guide, kept, outside = "engine notes\nfind the needle here\n", "guide\n", "kept notes\n", "needle outside the folder\n"
	notesFile := fx.write(t, "workspace/notes.md", notes)
	fx.write(t, "workspace/docs/guide.md", guide)
	keptFile := fx.write(t, "other/kept.txt", kept)
	other := filepath.Dir(keptFile)
	target := fx.write(t, "outside/plain.txt", outside)
	must(t, os.Symlink(target, filepath.Join(fx.workspace, "leak.txt")))
	must(t, os.Symlink(filepath.Dir(target), filepath.Join(fx.workspace, "linked")))

	// A temporary private profile, and the built engine with nothing of a desktop
	// application: it is the binary that runs, and every path it is given is the
	// fixture's own.
	info, err := os.Lstat(fx.profile)
	must(t, err)
	if info.Mode().Perm() != 0700 {
		t.Fatalf("the profile's mode: %v", info.Mode())
	}
	e := fx.start(t)
	withoutDesktop(t, e)

	// Its status, and the connector's, before anything was granted.
	status := data[wire.Status](t, "Status", e.ok("core.status", wire.Empty{}, ""))
	if status.Pid != strconv.Itoa(e.command.Process.Pid) || status.BuildId != buildID || status.ProfileId != profileID ||
		status.BackendGeneration != e.context.BackendGeneration {
		t.Fatalf("status: %+v", status)
	}
	if seen := e.connection(); seen.Running || seen.Starting || seen.Session != nil {
		t.Fatalf("a connector before any grant: %+v", seen)
	}

	// The granted folder, and a second one that the revoke must leave alone.
	e.approve(fx.workspace, "read")
	revoked := fx.folder
	second := value(e.authority("add-other", addition(t, other)).WorkspaceId)
	c := e.connect()
	c.discover()
	if seen := e.connection(); !seen.Running || seen.Session == nil || !seen.Session.Open {
		t.Fatalf("after Connect: %+v", seen)
	}

	// Read, list and search give what the folder holds.
	if got := c.read("notes.md"); got.Text != notes {
		t.Fatalf("read: %q", got.Text)
	}
	if got := c.read("docs/guide.md"); got.Text != guide {
		t.Fatalf("read below a folder: %q", got.Text)
	}
	listed := data[wire.ComputerListResponse](t, "ComputerListResponse",
		c.ok("computer.workspace.list", c.target(map[string]any{"workspaceId": revoked, "relativePath": "."}), ""))
	for _, name := range []string{`"notes.md"`, `"docs/"`} {
		if !strings.Contains(string(listed.Entries), name) {
			t.Fatalf("the listing lacks %s: %s", name, listed.Entries)
		}
	}
	search := c.ok("computer.workspace.search", c.target(map[string]any{"workspaceId": revoked, "relativePath": ".", "pattern": "needle"}), "")
	found := data[wire.ComputerSearchResponse](t, "ComputerSearchResponse", search)
	if !strings.Contains(string(found.Matches), "notes.md") || !strings.Contains(string(found.Matches), "find the needle here") {
		t.Fatalf("search: %s", search.Data)
	}
	if strings.Contains(string(search.Data), "outside the folder") || strings.Contains(string(search.Data), "leak.txt") {
		t.Fatalf("search went out of the folder: %s", search.Data)
	}

	// A path out of the folder and a symlink that leads out give nothing.
	for path, want := range map[string]string{"../outside/plain.txt": "COMPUTER_PATH_INVALID", target: "COMPUTER_PATH_INVALID",
		"leak.txt": "WORKSPACE_PATH_REFUSED", "linked/plain.txt": "WORKSPACE_PATH_REFUSED"} {
		if code := c.refused("computer.workspace.read", c.target(map[string]any{"workspaceId": revoked, "relativePath": path}), ""); code != want {
			t.Fatalf("%s: %q, want %q", path, code, want)
		}
	}
	if code := c.refused("computer.workspace.list", c.target(map[string]any{"workspaceId": revoked, "relativePath": "linked"}), ""); code != "WORKSPACE_PATH_REFUSED" {
		t.Fatalf("a listing through a link: %q", code)
	}
	if got := c.read("notes.md"); got.Text != notes {
		t.Fatalf("read after the refusals: %q", got.Text)
	}

	// computer.sock publishes no browser action and serves none. The engine's own
	// pipe does name the browser's two methods: a browser peer would use them.
	if !slices.Contains(c.identity.Capabilities, "computer.workspace.read") {
		t.Fatalf("the socket's methods: %q", c.identity.Capabilities)
	}
	for _, name := range c.identity.Capabilities {
		if strings.HasPrefix(name, "chat.") || strings.Contains(name, "browser") {
			t.Fatalf("computer.sock publishes a browser action: %q", c.identity.Capabilities)
		}
	}
	for _, name := range []string{"chat.browser.next", "chat.browser.reply"} {
		if !slices.Contains(e.identity.Capabilities, name) {
			t.Fatalf("the engine's pipe no longer names %s: revise this journey", name)
		}
	}
	if code := c.refused("chat.browser.next", wire.BrowserNext{DeadlineMillis: deadline()}, ""); code != "capability_unavailable" {
		t.Fatalf("a browser call on computer.sock: %q", code)
	}

	// The revoke. The MCP process is told to leave, as its watch is what tells it.
	watching := c.start("computer.member.observe", wire.Empty{}, "")
	taking := e.start("computer.authority.change", fx.takeAway(), "take-away")
	if seen := c.outcome(watching); seen.Status != "ok" {
		t.Fatalf("the MCP process's watch: %s %s", seen.Status, value(seen.Code))
	}
	c.ok("computer.member.leave", wire.ComputerMemberLeave{}, "")
	made := e.changed(e.outcome(taking))
	if made.Status != "done" || !made.Stopped {
		t.Fatalf("the revoke: %s %s, stopped %t", made.Status, value(made.Code), made.Stopped)
	}
	gone(t, fx.runs(t)[0])
	c.cutOff("computer.workspace.read", c.target(map[string]any{"workspaceId": revoked, "relativePath": "notes.md"}), "")

	// The rest is as it was: the second folder is still approved and the files are
	// untouched. A new session of the connector reads it and not the revoked one.
	_, document := e.publish("publish-revoked")
	onlySecond(t, document, other, second)
	content(t, notesFile, notes)
	content(t, keptFile, kept)
	e.authority("verify-other", wire.ComputerAuthorityChange{Command: `{"kind":"computer.verify-workspace","workspaceId":"` + second + `"}`,
		Verify: &wire.ComputerAuthorityVerify{WorkspaceId: second}})
	e.connects("again")
	after := e.joins()
	serves(after, revoked, second, kept)

	// The stop, with the client still running: the engine retires, leaves by
	// itself and cleanly, and takes every process it started with it.
	started := descendants(e.command.Process.Pid)
	if len(started) == 0 {
		t.Fatal("no process of the engine's to look for: the connector's client should run")
	}
	after.ok("computer.member.leave", wire.ComputerMemberLeave{}, "")
	client := e.fx.standIn(t)
	e.push(client, true)
	quitBy := deadline()
	stopped := data[wire.ComputerConnectorStopped](t, "ComputerConnectorStopped",
		e.ok("computer.connector.stop", wire.ComputerConnectorStop{Kind: "quit", DeadlineMillis: &quitBy}, "quit"))
	if stopped.Status != "done" {
		t.Fatalf("the stop of the connector: %s %s", stopped.Status, value(stopped.Code))
	}
	e.stop(t)
	leftNone(t, started)
	gone(t, fx.runs(t)[1])

	// A second start on the same profile serves what is still granted, only.
	next := fx.start(t)
	_, document = next.publish("publish-next")
	onlySecond(t, document, other, second)
	again := next.reconnect()
	serves(again, revoked, second, kept)
	started = descendants(next.command.Process.Pid)
	if len(started) == 0 {
		t.Fatal("no process of the second engine's to look for")
	}
	again.ok("computer.member.leave", wire.ComputerMemberLeave{}, "")
	if got := next.stops("stop-next"); got != "done" {
		t.Fatal("the stop of the connector:", got)
	}
	next.stop(t)
	leftNone(t, started)
}

// The engine's pipe offers a chat send with nothing to carry it out: with no
// browser peer a dispatch is not refused at once. The engine queues the request
// for a page, waits out its own step of twelve seconds and answers that the
// outcome is unknown. From then on it cannot retire, and the end of its pipe
// ends it with a failure. That is today's behaviour, and none of it hangs; an
// explicit refusal before any effect, and a clean exit after it, are not there.
func TestWithNoBrowserPeerADispatchEndsUnknown(t *testing.T) {
	t.Parallel()
	e := newFixture(t).start(t)
	p := &page{e: e}
	turn := p.follows("create", nil)
	// The answer is awaited under the harness's bound, so a hang fails here.
	got := e.outcome(p.dispatch(turn.HandleId, "send"))
	if got.Status != "unknown" || value(got.Code) != "owner_outcome_unknown" {
		t.Fatalf("a dispatch with no browser: %s %s %s", got.Status, value(got.Code), got.Data)
	}
	// It goes on answering, and cannot be retired.
	e.ok("core.status", wire.Empty{}, "")
	retiring := e.call("core.retirement.prepare", wire.CoreRetirementPrepare{HandoffId: "handoff-headless"}, "retire")
	if retiring.Status != "unknown" || value(retiring.Code) != "NATIVE_RETIREMENT_UNKNOWN" {
		t.Fatalf("a retirement after it: %s %s", retiring.Status, value(retiring.Code))
	}
	// The harness requires a clean exit, so this case ends the engine itself.
	must(t, e.input.Close())
	select {
	case <-e.exited:
		e.ended = true
	case <-time.After(answerBound):
		t.Fatal("the engine did not stop")
	}
	if e.exit == nil || e.command.ProcessState.ExitCode() != 1 || !strings.Contains(e.stderr.String(), "CHAT_LIFECYCLE_UNSETTLED") {
		t.Fatalf("the engine ended with %v: %s", e.exit, e.stderr)
	}
}

// withoutDesktop requires that the engine was given nothing of a desktop
// application.
func withoutDesktop(t *testing.T, e *engine) {
	t.Helper()
	if e.command.Path != binary || len(e.command.ExtraFiles) != 0 {
		t.Fatalf("the engine runs as %s with %d more files", e.command.Path, len(e.command.ExtraFiles))
	}
	given := slices.Clone(e.command.Args[1:])
	for _, pair := range e.command.Env {
		name, held, _ := strings.Cut(pair, "=")
		if strings.HasPrefix(name, "ELECTRON") {
			t.Fatal("the environment names Electron:", pair)
		}
		if name != "PATH" {
			given = append(given, held)
		}
	}
	for _, each := range given {
		if strings.Contains(strings.ToLower(each), "electron") || filepath.IsAbs(each) && !strings.HasPrefix(each, e.fx.root+string(filepath.Separator)) {
			t.Fatalf("the engine is given %q, outside the fixture", each)
		}
	}
}

// onlySecond requires that the saved document approves the second folder alone.
func onlySecond(t *testing.T, document []byte, root, id string) {
	t.Helper()
	if approved := folders(t, document); len(approved) != 1 || approved[root] != id {
		t.Fatalf("the approved folders: %v", approved)
	}
}

// serves requires that a session reads the second folder and gives nothing of
// the revoked one, which its own folder names.
func serves(c *connector, revoked, second, kept string) {
	c.t.Helper()
	catalogue := c.ok("computer.workspace.catalogue", c.target(nil), "")
	if strings.Contains(string(catalogue.Data), revoked) || !strings.Contains(string(catalogue.Data), second) {
		c.t.Fatalf("the catalogue: %s", catalogue.Data)
	}
	if code := c.refused("computer.workspace.read", c.target(map[string]any{"workspaceId": revoked, "relativePath": "notes.md"}), ""); code != "AUTHORITY_PATH_DENIED" {
		c.t.Fatalf("the revoked read: %q", code)
	}
	c.ok("computer.workspace.bootstrap", c.target(map[string]any{"workspaceId": second, "relativeDirectory": "."}), "")
	got := data[wire.ComputerReadResponse](c.t, "ComputerReadResponse",
		c.ok("computer.workspace.read", c.target(map[string]any{"workspaceId": second, "relativePath": "kept.txt"}), ""))
	if got.Text != kept {
		c.t.Fatalf("the second folder reads %q", got.Text)
	}
}

// descendants are the processes below parent that run now.
func descendants(parent int) []int {
	below := map[int][]int{}
	paths, _ := filepath.Glob("/proc/[0-9]*/stat")
	for _, path := range paths {
		pid, _ := strconv.Atoi(filepath.Base(filepath.Dir(path)))
		if _, of, running := processState(pid); running {
			below[of] = append(below[of], pid)
		}
	}
	found := slices.Clone(below[parent])
	for n := 0; n < len(found); n++ {
		found = append(found, below[found[n]]...)
	}
	return found
}

// leftNone waits until none of those processes runs.
func leftNone(t *testing.T, started []int) {
	t.Helper()
	until(t, "the end of every process the engine started", func() bool {
		return !slices.ContainsFunc(started, func(pid int) bool {
			_, _, running := processState(pid)
			return running
		})
	})
}
