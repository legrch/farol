//go:build darwin || linux

// What the engine leaves when it dies with a tool call of the connector under
// way, and when it dies again while the next one opens the profile.
package engine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// searched are the files of a tree large enough that its search is seen under
// way: each file's access time is set before its change, so that a read moves
// it.
func searched(t *testing.T, fx *fixture) []string {
	t.Helper()
	line := bytes.Repeat([]byte("nothing of interest here\n"), 400)
	var files []string
	for i := range 600 {
		files = append(files, fx.write(t, fmt.Sprintf("workspace/tree/%04d.txt", i), string(line)))
	}
	unread(t, files)
	return files
}

func unread(t *testing.T, files []string) {
	t.Helper()
	for _, file := range files {
		info, err := os.Lstat(file)
		must(t, err)
		must(t, os.Chtimes(file, info.ModTime().Add(-time.Hour), info.ModTime()))
	}
}

// read counts the files that were read since unread.
func read(t *testing.T, files []string) (number int) {
	t.Helper()
	for _, file := range files {
		info, err := os.Lstat(file)
		must(t, err)
		if accessed(info).After(info.ModTime().Add(-time.Minute)) {
			number++
		}
	}
	return number
}

// The engine dies while a search of the connector reads the folder. The caller
// gets no result, the next engine reads nothing of the folder by itself and
// serves the search that is asked of it.
func TestAKillDuringAConnectorReadRepeatsNothing(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	fx.write(t, "workspace/status.txt", before)
	files := searched(t, fx)
	e := fx.start(t)
	e.approve(fx.workspace, "read")
	c := e.connect()
	c.discover()
	query := map[string]any{
		"workspaceId":  fx.folder,
		"relativePath": "tree",
		"pattern":      "needle",
	}
	// An access time does not tell who read, and on a hosted Mac something else
	// reads these files. So a read found there is held against a time without an
	// engine. When the files are read then too, the round proves nothing. When they
	// are not, it is the engine's: an engine that reads by itself does so at every
	// start, so the second such round fails and one burst of a stranger does not.
	const rounds, quiet = 5, 3 * time.Second
	blamed := 0
	for round := 1; ; round++ {
		// The kill can come too late, after the search ended. That is a missed
		// moment, not a fault of the engine: it is tried again over the next one.
		for attempt := 1; ; attempt++ {
			unread(t, files)
			searching := c.start("computer.workspace.search", c.target(query), "")
			until(t, "a file of the search read", func() bool { return read(t, files) > 0 })
			e.kill(t)
			answer, answered := c.told(searching)
			got := read(t, files)
			if got < len(files) && !(answered && answer.Status == "ok") {
				break
			}
			if attempt == 5 {
				t.Fatalf("no search was killed under way in %d attempts: the last had read %d of %d files", attempt, got, len(files))
			}
			e, c = again(t, fx)
		}
		unread(t, files)
		started := time.Now()
		e, c = again(t, fx)
		took := time.Since(started)
		got := read(t, files)
		if got == 0 {
			break
		}
		if runtime.GOOS != "darwin" {
			t.Fatalf("the next engine was asked for nothing and read %d files", got)
		}
		e.kill(t)
		unread(t, files)
		alone := 0
		for since := time.Now(); alone == 0 && time.Since(since) < max(took, quiet); time.Sleep(50 * time.Millisecond) {
			alone = read(t, files)
		}
		t.Logf("round %d: %d files read with the next engine in %v, %d without one", round, got, took, alone)
		if alone == 0 {
			blamed++
		}
		if blamed == 2 {
			t.Fatal("the next engine was asked for nothing and read files in two rounds, and nobody read them without it")
		}
		if round == rounds {
			t.Fatalf("no round of %d was free of another reader", rounds)
		}
		// The next round is worth something once the other reader is done.
		for since := time.Now(); alone != 0; alone = read(t, files) {
			if time.Since(since) > time.Minute {
				t.Log("the files are still read after a minute without an engine")
				break
			}
			unread(t, files)
			time.Sleep(quiet)
		}
		e, c = again(t, fx)
	}
	found := data[wire.ComputerSearchResponse](t, "ComputerSearchResponse",
		c.ok("computer.workspace.search", c.target(query), ""))
	if string(found.Matches) != "[]" {
		t.Fatalf("search: %s", found.Matches)
	}
	e.end(t)
}

// opening starts the engine over a killed one and kills it, before anything was
// asked of it, once number paths of its files differ from the start, or once
// fewer do and the files have been quiet for a moment.
func (fx *fixture) opening(t *testing.T, number int) {
	t.Helper()
	command := fx.serve("host-killed-" + strconv.Itoa(number))
	input, err := command.StdinPipe()
	must(t, err)
	defer input.Close()
	var said bytes.Buffer
	command.Stdout = &said
	seen := fx.files()
	must(t, command.Start())
	exited := make(chan error, 1)
	go func() { exited <- command.Wait() }()
	ended := false
	// A failure below must not leave it running.
	defer func() {
		if !ended {
			_ = command.Process.Kill()
			<-exited
		}
	}()
	differed, previous, last := map[string]bool{}, seen, time.Now()
	until(t, "a file of the opening engine", func() bool {
		now := fx.files()
		if changed(previous, now) {
			previous, last = now, time.Now()
		}
		for path, held := range now {
			if seen[path] != held {
				differed[path] = true
			}
		}
		for path := range seen {
			if _, kept := now[path]; !kept {
				differed[path] = true
			}
		}
		return len(differed) >= number || len(differed) > 0 && time.Since(last) > 300*time.Millisecond
	})
	t.Logf("killing the opening engine with %d paths changed", len(differed))
	must(t, command.Process.Kill())
	<-exited
	ended = true
	if said.Len() != 0 {
		t.Fatalf("an engine that was asked nothing answered: %q", said.String())
	}
}

// The engine is killed, and the next one is killed while it opens the profile.
// The one after it opens the profile, serves the approval and starts the
// connection.
func TestASecondKillDuringTheOpeningLeavesTheProfileOpenable(t *testing.T) {
	t.Parallel()
	for _, number := range []int{1, 3} {
		t.Run("after "+strconv.Itoa(number)+" changed paths", func(t *testing.T) {
			t.Parallel()
			fx := newFixture(t)
			file := fx.write(t, "workspace/status.txt", before)
			e := fx.start(t)
			e.approve(fx.workspace, "write")
			c := e.connect()
			c.discover()
			completed(t, c.ok("computer.workspace.edit", c.edit("status.txt", digest(before), "draft", "published"), operation), "status.txt")
			e.kill(t)
			fx.opening(t, number)

			third, joined := again(t, fx)
			completed(t, joined.receipt(operation, "status.txt"), "status.txt")
			content(t, file, after)
			if got := joined.read("status.txt"); got.Text != after {
				t.Fatalf("read: %q", got.Text)
			}
			third.end(t)
		})
	}
}

// killedLine notes each of its runs and then stays, with a descendant.
const killedLine = `echo run >>runs; echo "$TMPDIR" >scratch; setsid sleep 60 & echo $! >deep; echo $$ >shell; sleep 60`

// The engine dies while a command of the connector runs, with a descendant in a
// session of its own. No process of the command is left, the next engine does
// not run it again and runs the next one. macOS has no hermetic Shell: it needs
// a packaged host, and its engine's death is promised less.
func TestAKillWhileACommandRunsLeavesNoProcessAndRunsItOnce(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("NOT RUN: only the Linux fence gives a hermetic build a Shell")
	}
	if os.Geteuid() == 0 {
		t.Skip("NOT RUN: the fence refuses root")
	}
	fx := newFixture(t)
	e := fx.start(t)
	e.approve(fx.workspace, "write")
	allowCommands(e)
	c := e.connect()
	c.discover()
	first := c.command("first", killedLine)
	if first.Status == "refused" && value(first.NativeRefusalReason) == "confinement_policy" {
		t.Skip("NOT RUN: this kernel cannot fence a command")
	}
	started := data[wire.ComputerConnectorProcessStarted](t, "ComputerConnectorProcessStarted", first)
	noted := func(name string) string {
		raw, _ := os.ReadFile(filepath.Join(fx.workspace, name))
		return strings.TrimSpace(string(raw))
	}
	until(t, "the command running", func() bool { return noted("shell") != "" && noted("deep") != "" })
	// The private directory outlives an engine that dies: the test removes it.
	if scratch := noted("scratch"); strings.HasPrefix(scratch, "/tmp/farol-shell-") {
		t.Cleanup(func() { _ = os.RemoveAll(scratch) })
	}
	shell, err := strconv.Atoi(noted("shell"))
	must(t, err)
	deep, err := strconv.Atoi(noted("deep"))
	must(t, err)
	_, supervisor, running := processState(shell)
	if !running || supervisor == e.command.Process.Pid {
		t.Fatalf("the shell's parent: %d, running %t", supervisor, running)
	}
	tree := []int{shell, deep, supervisor}
	t.Cleanup(func() {
		for _, pid := range tree {
			if _, _, running := processState(pid); running && t.Failed() {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})

	e.kill(t)
	until(t, "no process of the command", func() bool {
		return !slices.ContainsFunc(tree, func(pid int) bool { _, _, running := processState(pid); return running })
	})

	next, joined := again(t, fx)
	next.noticesOnce()
	if runs := noted("runs"); runs != "run" {
		t.Fatalf("the command ran again by itself: %q", runs)
	}
	old := joined.call("computer.process.read", wire.ComputerConnectorProcessRead{
		Execution:    joined.opened.Execution,
		CallId:       joined.callID(),
		OperationId:  "first",
		Handle:       started.Handle,
		StdoutOffset: "0",
		StderrOffset: "0",
	}, "")
	if old.Status == "ok" {
		t.Fatalf("the next connector reads the killed command: %s", old.Data)
	}
	// The killed line meets the operation's durable reservation, and a computer
	// that lost its commands would refuse it with another code. Any line after it
	// meets this run's own record of the operation.
	for _, repeat := range []struct {
		line string
		code string
	}{{killedLine, "PROCESS_RESERVATION_UNKNOWN"}, {"echo run >>runs", "PROCESS_OUTCOME_UNKNOWN"}} {
		if got := joined.command("first", repeat.line); got.Status != "unknown" || value(got.Code) != repeat.code {
			t.Fatalf("the killed operation sent again with %q: %s %s %s", repeat.line, got.Status, value(got.Code), got.Data)
		}
	}
	second := data[wire.ComputerConnectorProcessStarted](t, "ComputerConnectorProcessStarted", joined.command("second", "echo run >>again"))
	until(t, "the end of the next command", func() bool {
		return data[wire.ComputerConnectorProcessResult](t, "ComputerConnectorProcessResult", joined.ok("computer.process.read",
			wire.ComputerConnectorProcessRead{
				Execution:    joined.opened.Execution,
				CallId:       joined.callID(),
				OperationId:  "second",
				Handle:       second.Handle,
				StdoutOffset: "0",
				StderrOffset: "0",
			}, "")).RootState == "exited"
	})
	if ran := noted("again"); ran != "run" {
		t.Fatalf("the next command did not run once: %q", ran)
	}
	if runs := noted("runs"); runs != "run" {
		t.Fatalf("the killed command ran again: %q", runs)
	}

	// A later command that dies with its engine is told too, though the notice of
	// the first one is still in the log.
	data[wire.ComputerConnectorProcessStarted](t, "ComputerConnectorProcessStarted", joined.command("third", "echo $$ >third; sleep 60"))
	until(t, "the third command running", func() bool { return noted("third") != "" })
	third, err := strconv.Atoi(noted("third"))
	must(t, err)
	tree = append(tree, third)
	next.kill(t)
	until(t, "no process of the third command", func() bool { _, _, running := processState(third); return !running })
	last := fx.start(t)
	last.noticesOnce()
	last.kill(t)
	// Nothing was interrupted since.
	quiet := fx.start(t)
	if quiet.notices() {
		t.Fatal("the same command is noticed by every start")
	}
	quiet.end(t)
}

// notices asks for the notice of an interrupted command, as the desktop does at
// its start, and reports whether one was written.
func (e *engine) notices() bool {
	e.t.Helper()
	return data[wire.OperationLogInterruptedResponse](e.t, "OperationLogInterruptedResponse",
		e.ok("operation.log.interrupted", wire.OperationLogInterruptedRequest{}, "")).Recorded
}

func (e *engine) noticesOnce() {
	e.t.Helper()
	if !e.notices() || e.notices() {
		e.t.Fatal("the interrupted command was not noticed once")
	}
}

// allowCommands is what the owner does before a command runs: a new computer
// runs none, the fence needs the file policy of the approved roots, and a folder
// gives a Shell only once it was verified under both.
func allowCommands(e *engine) {
	e.t.Helper()
	var shown struct {
		Computer struct {
			CommandGeneration uint64
		}
	}
	must(e.t, json.Unmarshal(e.fx.saved(e.t), &shown))
	grant := command("computer.update-commands", "commands", map[string]any{"commands": "workspace"}, "commands")
	grant.Change.CommandGeneration = new(strconv.FormatUint(shown.Computer.CommandGeneration, 10))
	e.authority("commands", grant)
	e.authority("policy", command("computer.update-file-policy", "policy", map[string]any{"filePolicy": "approved-roots-v1"}, "filePolicy"))
	e.authority("verify-folder", wire.ComputerAuthorityChange{Command: `{"kind":"computer.verify-workspace","workspaceId":"` + e.fx.folder + `"}`,
		Verify: &wire.ComputerAuthorityVerify{WorkspaceId: e.fx.folder}})
}

// command starts one command of the connector in the first folder.
func (c *connector) command(operation, line string) wire.Outcome {
	c.t.Helper()
	return c.call("computer.process.start", wire.ComputerConnectorProcessStart{
		Execution:   c.opened.Execution,
		CallId:      c.callID(),
		WorkspaceId: new(c.folder),
		RelativeCwd: ".",
		Command:     line,
		Write:       new(true),
	}, operation)
}

// processState reads a Linux process: its parent and whether it still runs. One
// that only waits to be reaped does not.
func processState(pid int) (state string, parent int, running bool) {
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return "", 0, false
	}
	_, after, found := bytes.Cut(raw, []byte(") "))
	fields := strings.Fields(string(after))
	if !found || len(fields) < 2 {
		return "", 0, false
	}
	parent, _ = strconv.Atoi(fields[1])
	return fields[0], parent, fields[0] != "Z" && fields[0] != "X"
}
