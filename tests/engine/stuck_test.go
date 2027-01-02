//go:build darwin || linux

package engine

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// tree is every file of the profile's state with a digest of its bytes.
func (fx *fixture) tree(t *testing.T) map[string][sha256.Size]byte {
	t.Helper()
	found := map[string][sha256.Size]byte{}
	must(t, filepath.WalkDir(fx.state, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		raw, err := os.ReadFile(path)
		found[strings.TrimPrefix(path, fx.state)] = sha256.Sum256(raw)
		return err
	}))
	return found
}

// refusedBeside starts a second core over the profile of one that lives and
// waits for it to leave.
func (fx *fixture) refusedBeside(t *testing.T) string {
	t.Helper()
	second := fx.launch(t)
	reply := second.await(second.start("core.handshake", greeting(), ""))
	if reply.Error == nil || reply.Error.Message != "FRESH_SESSION_CLAIM_BUSY" {
		t.Fatal("the second start was not refused", reply)
	}
	if !second.waitForRefusal(answerBound) {
		t.Fatal("the second engine stayed")
	}
	if second.exit == nil {
		t.Fatal("second core served the profile")
	}
	return second.stderr.String()
}

// A timeout leaves the harness responsible for ending and reaping the child.
func (e *engine) waitForRefusal(limit time.Duration) bool {
	select {
	case <-e.exited:
		e.ended = true
		_ = e.input.Close() // Wait also closes the input pipe.
		return true
	case <-time.After(limit):
		return false
	}
}

func TestContestedEngineTimeoutLeavesCleanupArmed(t *testing.T) {
	input, writer, err := os.Pipe()
	must(t, err)
	defer input.Close()
	defer writer.Close()
	second := &engine{
		input:  writer,
		exited: make(chan struct{}),
	}
	if second.waitForRefusal(0) || second.ended {
		t.Fatal("gave up ownership before exit")
	}
	close(second.exited)
	if !second.waitForRefusal(answerBound) || !second.ended {
		t.Fatal("missed the exit")
	}
	if _, err := writer.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Fatal(err)
	}
}

// A core started beside one that lives owns nothing of the profile and writes
// nothing: the living one still admits the member of its connector.
func TestASecondCoreChangesNothingOfTheLivingOne(t *testing.T) {
	t.Parallel()
	fx, e, _ := serving(t)
	before := fx.tree(t)
	fx.refusedBeside(t)
	if after := fx.tree(t); !maps.Equal(before, after) {
		t.Fatalf("the second core wrote: %d files before, %d after", len(before), len(after))
	}
	e.joins()
	e.end(t)
}

// killOnce kills the engine once what it was asked has left its trace on disk.
// A wait of a fixed length ends before that on a busy machine.
// later is how much further the engine gets.
func (e *engine) killOnce(left func() bool, later ...time.Duration) {
	e.t.Helper()
	for deadline := time.Now().Add(answerBound); !left(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(deadline) {
			e.t.Fatal("the engine left no trace of what it was asked")
		}
	}
	for _, more := range later {
		time.Sleep(more)
	}
	e.kill(e.t)
}

// unfinished is the phase of the newest original Stop of the profile where it is
// not finished, and empty otherwise.
func (fx *fixture) unfinished(t *testing.T) string {
	t.Helper()
	var phase string
	must(t, filepath.WalkDir(fx.profile, func(path string, entry fs.DirEntry, err error) error {
		// A file that a running engine renamed away is none to read.
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil || entry.Name() != "computer-stop-prerequisite.json" {
			return err
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var ledger struct {
			Entries []struct {
				Phase string `json:"phase"`
			} `json:"entries"`
		}
		err = json.Unmarshal(raw, &ledger)
		if n := len(ledger.Entries); n > 0 {
			phase = ledger.Entries[n-1].Phase
		}
		return err
	}))
	if phase == "prerequisite_complete" || phase == "refused_before_stop" {
		return ""
	}
	return phase
}

// another is the owner's consent to a second folder: a change of the folders
// that drains a running connector under an original Stop. A change which only
// takes access away records none.
func (fx *fixture) another(t *testing.T) wire.ComputerAuthorityChange {
	t.Helper()
	root, label, access := filepath.Join(filepath.Dir(fx.workspace), "another"), "Another", "read"
	must(t, os.MkdirAll(root, 0700))
	device, inode := identity(t, root)
	return wire.ComputerAuthorityChange{Command: `{"kind":"computer.add-workspace","access":"` + access + `"}`,
		Add: &wire.ComputerAuthorityAdd{
			Access: &access,
			Picked: &wire.FolderPicked{
				Answer: "chosen",
				Root:   &root,
				Label:  &label,
				Identity: &wire.FolderRootIdentity{
					Device: strconv.FormatUint(device, 10),
					Inode:  strconv.FormatUint(inode, 10),
				},
			},
		}}
}

// changing serves and starts a change of the folders that cannot end soon: the
// client ignores its end, or a member never leaves.
func changing(t *testing.T, member bool) (*fixture, *engine, tunnel) {
	t.Helper()
	fx := newFixture(t)
	client := fx.standIn(t)
	if !member {
		fx.write(t, filepath.Join("home", deafName), "")
	}
	e := fx.start(t)
	e.approve(fx.workspace, "write")
	e.push(client, false)
	e.choose(client)
	e.connects("connect")
	if member {
		e.joins()
	}
	return fx, e, client
}

// readable publishes the settings of a core a Stop restricts: the publication
// is refused, nothing is served and the document is shown all the same.
func (e *engine) readable(operation string) {
	e.t.Helper()
	answer := data[wire.SettingsDocumentAnswer](e.t, "SettingsDocumentAnswer",
		e.call("computer.settings.document.publish", wire.Empty{}, operation))
	if answer.Status != "refused" || value(answer.Code) != "AUTHORITY_CHANGE_IN_PROGRESS" ||
		answer.State.Document == nil || answer.State.Served != "none" {
		e.t.Fatalf("%s: %s %s served %s, document %v", operation, answer.Status, value(answer.Code), answer.State.Served, answer.State.Document != nil)
	}
}

// takes is what a later core does after a Stop its predecessor left: it reads
// the settings, serves them, starts the connector and takes the change again.
func (e *engine) takes(client tunnel) {
	e.t.Helper()
	if state, _ := e.publish("publish-next"); state.Served != "granted" {
		e.t.Fatal("the saved folders are served as", state.Served)
	}
	e.push(client, false)
	if got := e.starts("start", "again"); got != "done" {
		e.t.Fatal("a start of the next core:", got)
	}
	e.authority("take-away-again", e.fx.takeAway())
}

// A core killed inside a change of the folders leaves its original Stop
// unfinished. The next one has proven that run over and is not bound by it.
func TestTheNextCoreIsNotBoundByAStopItsPredecessorLeft(t *testing.T) {
	t.Parallel()
	for name, member := range map[string]bool{
		"a slow client":   false,
		"a living member": true,
	} {
		for _, later := range []time.Duration{0, 200 * time.Millisecond} {
			t.Run(name+" "+later.String(), func(t *testing.T) {
				t.Parallel()
				fx, e, client := changing(t, member)
				address := fx.runs(t)[0]
				e.start("computer.authority.change", fx.another(t), "add")
				e.killOnce(func() bool { return fx.unfinished(t) != "" }, later)
				gone(t, address)
				if fx.unfinished(t) == "" {
					t.Fatal("the kill left no unfinished Stop")
				}
				next := fx.start(t)
				next.takes(client)
				next.end(t)
			})
		}
	}
}

// An unfinished Stop holds every change of Codex back, but not the word that
// another file than the saved one failed its check: that is answered as it is,
// and no Stop is asked for it.
func TestAFailedCheckOfAnotherCodexPassesAnUnfinishedStop(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	client := fx.standIn(t)
	e := fx.start(t)
	e.approve(fx.workspace, "write")
	e.authority("codex", fx.codexChoice(t))
	e.push(client, false)
	e.choose(client)
	e.connects("connect")
	e.joins()
	address := fx.runs(t)[0]
	made := e.changed(e.ok("computer.authority.change", fx.another(t), "add"))
	left := fx.unfinished(t)
	if made.Status != "unknown" || left == "" {
		t.Fatalf("the change that left the Stop: %s %s", made.Status, value(made.Code))
	}
	failed := func(operation, name string) wire.ComputerAuthorityChanged {
		fx.breaksCodex(t, name)
		return e.changed(e.ok("computer.authority.change", fx.codexAt(t, name), operation))
	}
	before := fx.saved(t)
	if other := failed("other", "another"); other.Status != "done" || other.Code != nil || other.Codex == nil || value(other.Codex.Code) != "CODEX_HOST_PROBE_FAILED" ||
		other.Stopped || other.Recorded {
		t.Errorf("a check of another file: %+v", other)
	}
	if chosen := failed("chosen", "chosen"); chosen.Status == "done" || value(chosen.Code) == "" {
		t.Errorf("a check of the saved file: %s %s", chosen.Status, value(chosen.Code))
	}
	if !bytes.Equal(before, fx.saved(t)) || fx.unfinished(t) != left {
		t.Error("the settings or the Stop moved")
	}
	e.kill(t)
	gone(t, address)
}

// A member that never leaves ends the change unconfirmed. The core that wrote
// the Stop stays bound by it, so a second one is refused having written nothing;
// the one after it takes the profile over.
func TestAStopWhoseMemberNeverLeftBindsItsOwnCoreAlone(t *testing.T) {
	t.Parallel()
	fx, e, client := changing(t, true)
	address := fx.runs(t)[0]
	made := e.changed(e.ok("computer.authority.change", fx.another(t), "add"))
	if made.Status != "unknown" || fx.unfinished(t) == "" {
		t.Fatalf("the change: %s %s", made.Status, value(made.Code))
	}
	again := e.changed(e.ok("computer.authority.change", fx.another(t), "add-same-core"))
	if again.Status == "done" {
		t.Fatal("the core that wrote the Stop ran another change")
	}
	e.readable("publish-same-core")
	before := fx.tree(t)
	fx.refusedBeside(t)
	if !maps.Equal(before, fx.tree(t)) {
		t.Fatal("the second core wrote")
	}
	e.kill(t)
	gone(t, address)
	next := fx.start(t)
	next.takes(client)
	next.end(t)
}

// A change which only takes access away passes a Stop that restricts its own
// core: it is saved, nothing is published over the Stop, and neither that core
// nor the next one serves more than it left.
func TestAReductionPassesTheStopThatRestrictsItsCore(t *testing.T) {
	t.Parallel()
	fx, e, client := changing(t, true)
	address := fx.runs(t)[0]
	made := e.changed(e.ok("computer.authority.change", fx.another(t), "add"))
	if made.Status != "unknown" || fx.unfinished(t) == "" {
		t.Fatalf("the change that left the Stop: %s %s", made.Status, value(made.Code))
	}
	left := fx.unfinished(t)
	removed := e.changed(e.ok("computer.authority.change", fx.takeAway(), "take-away"))
	narrowed, err := base64.StdEncoding.DecodeString(value(removed.State.Document))
	must(t, err)
	if removed.Status != "done" || removed.State.Served != "none" || len(narrowed) == 0 ||
		strings.Contains(string(narrowed), fx.workspace) || fx.unfinished(t) != left {
		t.Fatalf("the reduction: %s %s served %s, saved %s",
			removed.Status, value(removed.Code), removed.State.Served, narrowed)
	}
	// What gives access, and the owner's own Disconnect, say what ends it.
	if again := e.changed(e.ok("computer.authority.change", fx.another(t), "add-again")); again.Status != "refused" ||
		value(again.Code) != "AUTHORITY_STOP_UNFINISHED" {
		t.Errorf("a change which gives access: %s %s", again.Status, value(again.Code))
	}
	bound := data[wire.ComputerConnectorStopped](t, "ComputerConnectorStopped",
		e.ok("computer.connector.stop", wire.ComputerConnectorStop{Kind: "owner"}, "stop-same-core"))
	if bound.Status != "refused" || value(bound.Code) != "AUTHORITY_STOP_UNFINISHED" {
		t.Errorf("Disconnect in the core the Stop binds: %s %s", bound.Status, value(bound.Code))
	}
	// So do his Connect, his repair and a new key.
	for _, kind := range []string{"start", "repair"} {
		if got := e.starts(kind, kind+"-same-core"); got != "refused AUTHORITY_STOP_UNFINISHED" {
			t.Errorf("a %s in the core the Stop binds: %s", kind, got)
		}
	}
	keyed := data[wire.ComputerConnectorConnected](t, "ComputerConnectorConnected", e.ok("computer.connector.connect", e.shownConnect(saved), "key-same-core"))
	if keyed.Status != "refused" || value(keyed.Code) != "AUTHORITY_STOP_UNFINISHED" {
		t.Errorf("a key in the core the Stop binds: %s %s at %s", keyed.Status, value(keyed.Code), keyed.Step)
	}
	e.readable("publish-same-core")
	e.kill(t)
	gone(t, address)
	next := fx.start(t)
	narrow := func(operation string) {
		t.Helper()
		state, served := next.publish(operation)
		if state.Served != "empty" || strings.Contains(string(served), fx.workspace) {
			t.Fatalf("%s: the next core serves %s: %s", operation, state.Served, served)
		}
	}
	narrow("publish-next")
	next.push(client, false)
	stopped := data[wire.ComputerConnectorStopped](t, "ComputerConnectorStopped",
		next.ok("computer.connector.stop", wire.ComputerConnectorStop{Kind: "owner"}, "stop"))
	if stopped.Status != "done" {
		t.Fatalf("Disconnect: %s %s", stopped.Status, value(stopped.Code))
	}
	if got := next.starts("start", "again"); got != "done" {
		t.Fatal("a start of the next core:", got)
	}
	// The core of a connector serves the publication it began with, and no other
	// is made beside it.
	if served, fault := next.served(); served != "empty" {
		t.Fatal("beside the started connector:", served, fault)
	}
	if got := next.stops("stop-started"); got != "done" {
		t.Fatal("the stop of the started connector:", got)
	}
	narrow("publish-started")
	next.end(t)
}

// A shell command that is not proven over keeps the Stop: no later start takes
// the profile over, whether its marker was already set aside as history or not.
func TestAStopStaysWhileAShellCommandIsUnproven(t *testing.T) {
	t.Parallel()
	for name, prefix := range map[string]string{
		"a marker":    "shell-",
		"its history": "unresolved-shell-",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fx, e, client := changing(t, false)
			address := fx.runs(t)[0]
			e.start("computer.authority.change", fx.another(t), "add")
			e.killOnce(func() bool { return fx.unfinished(t) != "" })
			gone(t, address)
			left := fx.unfinished(t)
			if left == "" {
				t.Fatal("the kill left no unfinished Stop")
			}
			marker := filepath.Join(fx.state, "secure-mcp-connector", "computer-authority", "execution-fence",
				prefix+strings.Repeat("a", 64)+".json")
			must(t, os.MkdirAll(filepath.Dir(marker), 0700))
			must(t, os.WriteFile(marker, []byte("{}"), 0600))
			for _, start := range []string{"first", "second"} {
				next := fx.start(t)
				next.readable("publish-" + start)
				next.push(client, false)
				if got := next.starts("start", start); got == "done" {
					t.Fatalf("the %s start passed an unproven command", start)
				}
				if _, err := os.Lstat(marker); err != nil || fx.unfinished(t) != left {
					t.Fatal("the marker or the entry went", err)
				}
				next.kill(t)
			}
		})
	}
}

// quitsFresh is the desktop's Quit of a core that started fresh, which has no
// retirement: the connector's stop, the drain of the session, the end of the
// pipe. The next start is fresh again, as every start of the desktop is.
func (e *engine) quitsFresh(client tunnel) {
	e.t.Helper()
	e.disconnects(client)
	e.ok("core.fresh.close", wire.CoreFreshClose{}, "close-fresh")
	e.end(e.t)
}

// Neither the launch nor the successor of a lost core connects over folders that
// a Stop nobody finished was taking away. The first refusal takes back what was
// saved as running, so nothing is left to resume until the owner's own Start,
// and the launch after it resumes as before.
func TestNoLaunchResumesOverAStopNobodyFinished(t *testing.T) {
	t.Parallel()
	// As changing sets it up, with the folder checked: without a check no launch
	// resumes anything, and there would be nothing to keep back.
	fx := newFixture(t)
	client := fx.standIn(t)
	fx.write(t, filepath.Join("home", deafName), "")
	e := fx.start(t)
	e.approve(fx.workspace, "write")
	e.authority("verify-folder", wire.ComputerAuthorityChange{Command: `{"kind":"computer.verify-workspace","workspaceId":"` + fx.folder + `"}`,
		Verify: &wire.ComputerAuthorityVerify{WorkspaceId: fx.folder}})
	e.push(client, false)
	e.choose(client)
	e.connects("connect")
	address := fx.runs(t)[0]
	e.start("computer.authority.change", fx.another(t), "add")
	e.killOnce(func() bool { return fx.unfinished(t) != "" })
	gone(t, address)
	if fx.unfinished(t) == "" {
		t.Fatal("the kill left no unfinished Stop")
	}
	launch := func(clean, successor bool) (*engine, string) {
		next := fx.start(t)
		next.publish("publish-next")
		next.push(client, false)
		resumed := next.launches("launch", wire.ComputerResumeLaunch{
			PreviousRunClean: clean,
			Successor:        &successor,
		})
		if resumed.Status != "done" {
			t.Fatalf("the launch: %s %s", resumed.Status, value(resumed.Code))
		}
		return next, value(resumed.Outcome)
	}
	// Neither the successor of the killed core nor a launch after a clean run
	// gives the connection back.
	for i, run := range []struct {
		clean     bool
		successor bool
		want      string
	}{{false, true, "start-refused"}, {true, false, "skipped"}, {true, false, "skipped"}} {
		next, outcome := launch(run.clean, run.successor)
		if outcome != run.want || len(fx.runs(t)) != 1 || next.connection().Running {
			t.Fatalf("launch %d connected or was not refused: %s", i, outcome)
		}
		if i == 0 {
			next.linked("refused")
		}
		next.quitsFresh(client)
	}
	owner, _ := launch(true, false)
	if got := owner.starts("start", "owner"); got != "done" {
		t.Fatal("the owner's own start:", got)
	}
	if left := fx.unfinished(t); left != "" {
		t.Fatal("the owner connected and the Stop is still unfinished:", left)
	}
	owner.quitsFresh(client)
	last, outcome := launch(true, false)
	if outcome != "started" {
		t.Fatal("the launch after the owner's start:", outcome)
	}
	last.end(t)
	gone(t, fx.runs(t)[2])
}

// The desktop's Stop after a crash comes before every rule over the stop journal:
// it runs over the released entry, takes the saved runtime back and leaves the
// entry, which the owner's own start drops.
func TestTheStopAfterACrashRunsOverAStopNobodyFinished(t *testing.T) {
	t.Parallel()
	fx, e, client := changing(t, false)
	address := fx.runs(t)[0]
	e.start("computer.authority.change", fx.another(t), "add")
	e.killOnce(func() bool { return fx.unfinished(t) != "" })
	gone(t, address)
	left := fx.unfinished(t)
	if left == "" {
		t.Fatal("the kill left no unfinished Stop")
	}
	next := fx.start(t)
	next.publish("publish-next")
	next.push(client, false)
	if got := next.stops("stop"); got != "done" {
		t.Fatal("the stop after the crash:", got)
	}
	if state := next.savedRuntime("publish-stopped"); state != "" || fx.unfinished(t) != left {
		t.Fatalf("the saved runtime is %q and the entry %q", state, fx.unfinished(t))
	}
	if got := next.resumes("launch", false); got.Status != "done" || value(got.Outcome) != "skipped" || len(fx.runs(t)) != 1 {
		t.Fatalf("the launch: %s %s", got.Status, value(got.Outcome))
	}
	if got := next.starts("start", "owner"); got != "done" || fx.unfinished(t) != "" {
		t.Fatal("the owner's start:", got, fx.unfinished(t))
	}
	next.end(t)
}

// A release says nothing about commands. The core that releases, and then
// answers done to a removal and to a Stop, names the command whose end the
// killed one never saw: the desktop records it as that core starts.
func TestAReleaseForgetsNoCommandWithoutAProvenEnd(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" || os.Geteuid() == 0 {
		t.Skip("NOT RUN: only the Linux fence, not run as root, gives a hermetic build a Shell")
	}
	fx := newFixture(t)
	e := fx.start(t)
	e.approve(fx.workspace, "write")
	allowCommands(e)
	c := e.connect()
	c.discover()
	first := c.command("left", "sleep 60")
	if first.Status == "refused" && value(first.NativeRefusalReason) == "confinement_policy" {
		t.Skip("NOT RUN: this kernel cannot fence a command")
	}
	data[wire.ComputerConnectorProcessStarted](t, "ComputerConnectorProcessStarted", first)
	address := fx.runs(t)[0]
	e.start("computer.authority.change", fx.another(t), "add")
	e.killOnce(func() bool { return fx.unfinished(t) != "" })
	gone(t, address)
	if fx.unfinished(t) == "" {
		t.Fatal("the kill left no unfinished Stop")
	}
	next := fx.start(t)
	named := func() {
		t.Helper()
		if !data[wire.CoreFreshStatus](t, "CoreFreshStatus", next.ok("core.fresh.status", wire.Empty{}, "")).InterruptedCommand {
			t.Fatal("the command without a proven end is not named")
		}
	}
	named()
	next.takes(fx.standIn(t))
	stopped := data[wire.ComputerConnectorStopped](t, "ComputerConnectorStopped",
		next.ok("computer.connector.stop", wire.ComputerConnectorStop{Kind: "owner"}, "stop"))
	if stopped.Status != "done" {
		t.Fatalf("the Stop: %s %s", stopped.Status, value(stopped.Code))
	}
	named()
	next.end(t)
}

// The stop journal holds this many entries.
const journalled = 32

// An owner reaches more changes of the folders than that without any crash. The
// oldest history makes room.
func TestMoreChangesOfTheFoldersThanTheStopJournalHolds(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	client := fx.standIn(t)
	e := fx.start(t)
	e.approve(fx.workspace, "write")
	e.push(client, false)
	e.choose(client)
	e.connects("connect")
	starts := func(operation string) {
		t.Helper()
		if got := e.starts("start", operation); got != "done" {
			t.Fatal(operation, got)
		}
	}
	for n := 1; n <= journalled+2; n++ {
		step := strconv.Itoa(n)
		made := e.authority("add-"+step, fx.another(t))
		starts("start-added-" + step)
		// One core opens a bounded number of sessions in ten minutes.
		if n%(journalled/4) == 0 {
			e.end(t)
			e = fx.start(t)
			e.publish("publish-later-" + step)
			e.push(client, false)
		}
		e.authority("take-"+step, (&fixture{folder: value(made.WorkspaceId)}).takeAway())
		starts("start-taken-" + step)
	}
	e.end(t)
}
