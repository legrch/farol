//go:build darwin || linux

// What the engine leaves when it dies with a tool call of the connector under
// way, and when it dies again while the next one opens the profile.
package engine

import (
	"bytes"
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
	unread(t, files)
	query := map[string]any{"workspaceId": workspaceID, "relativePath": "tree", "pattern": "needle"}
	searching := c.start("computer.workspace.search", c.target(query), "")
	until(t, "a file of the search read", func() bool { return read(t, files) > 0 })
	e.kill(t)
	if answer, answered := c.told(searching); answered && answer.Status == "ok" {
		t.Fatalf("the search was answered before the kill: nothing was under way: %s", answer.Data)
	}
	if got := read(t, files); got == len(files) {
		t.Fatalf("every file was read before the kill")
	}
	unread(t, files)

	next, joined := again(t, fx)
	if got := read(t, files); got != 0 {
		t.Fatalf("the next engine read %d files by itself", got)
	}
	found := data[wire.ComputerSearchResponse](t, "ComputerSearchResponse",
		joined.ok("computer.workspace.search", joined.target(query), ""))
	if string(found.Matches) != "[]" {
		t.Fatalf("search: %s", found.Matches)
	}
	next.end(t)
}

// opening starts the engine over a killed one and kills it at the number-th time
// its files are seen to differ, before anything was asked of it.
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
	for differed := 0; differed < number; {
		until(t, "a file of the opening engine", func() bool {
			now := fx.files()
			if !changed(seen, now) {
				return false
			}
			seen = now
			return true
		})
		differed++
	}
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
		t.Run("at change "+strconv.Itoa(number), func(t *testing.T) {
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
	c := e.connect()
	c.discover()
	first := c.command("first", `echo run >>runs; echo "$TMPDIR" >scratch; setsid sleep 60 & echo $! >deep; echo $$ >shell; sleep 60`)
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
	if runs := noted("runs"); runs != "run" {
		t.Fatalf("the command ran again by itself: %q", runs)
	}
	old := joined.call("computer.process.read", wire.ComputerConnectorProcessRead{Execution: joined.opened.Execution, CallId: joined.callID(),
		OperationId: "first", Handle: started.Handle, StdoutOffset: "0", StderrOffset: "0"}, "")
	if old.Status == "ok" {
		t.Fatalf("the next connector reads the killed command: %s", old.Data)
	}
	if got := joined.command("first", "echo run >>runs"); got.Status == "ok" {
		t.Fatalf("the killed operation was accepted again: %s", got.Data)
	}
	data[wire.ComputerConnectorProcessStarted](t, "ComputerConnectorProcessStarted", joined.command("second", "echo run >>again"))
	until(t, "the next command", func() bool { return noted("again") == "run" })
	if runs := noted("runs"); runs != "run" {
		t.Fatalf("the killed command ran again: %q", runs)
	}
	next.end(t)
}

// command starts one command of the connector in the first folder.
func (c *connector) command(operation, line string) wire.Outcome {
	c.t.Helper()
	return c.call("computer.process.start", wire.ComputerConnectorProcessStart{Execution: c.opened.Execution, CallId: c.callID(),
		WorkspaceId: workspaceID, RelativeCwd: ".", Command: line, Write: true}, operation)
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
