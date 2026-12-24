//go:build linux

package engine

import (
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// An engine that lives for weeks may not keep, for each thing it was asked, a
// descriptor, a process or a file of state that holds no history. The log, the
// mutation records and the markers of past sessions are history and are not
// counted here; soak_linux_test.go measures all of it over a long run.
func TestAnEngineKeepsNothingOpenForWhatItWasAsked(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("NOT RUN: the fence refuses root")
	}
	fx := newFixture(t)
	fx.write(t, "workspace/status.txt", before)
	e := fx.start(t)
	e.approve(fx.workspace, "write")
	allowCommands(e)
	c := e.connect()
	c.discover()

	content, asked := before, 0
	run := func(name, line string) {
		t.Helper()
		started := c.command(name, line)
		if started.Status == "refused" && value(started.NativeRefusalReason) == "confinement_policy" {
			t.Skip("NOT RUN: this kernel cannot fence a command")
		}
		handle := data[wire.ComputerConnectorProcessStarted](t, "ComputerConnectorProcessStarted", started).Handle
		until(t, "the end of "+line, func() bool {
			read := data[wire.ComputerConnectorProcessResult](t, "ComputerConnectorProcessResult", c.ok("computer.process.read",
				wire.ComputerConnectorProcessRead{Execution: c.opened.Execution, CallId: c.callID(), OperationId: name,
					Handle: handle, StdoutOffset: "0", StderrOffset: "0"}, ""))
			return read.State != "running"
		})
	}
	// turn is some sixty operations of each kind, and the next connector session.
	turn := func() {
		t.Helper()
		for range 10 {
			asked++
			id := strconv.Itoa(asked)
			c.read("status.txt")
			from, to := "draft", "final"
			if strings.Contains(content, to) {
				from, to = to, from
			}
			c.ok("computer.workspace.edit", c.edit("status.txt", digest(content), from, to), "edit-"+id)
			content = strings.Replace(content, from, to, 1)
			// Refused: the file is no longer what this names, and no such file.
			c.call("computer.workspace.edit", c.edit("status.txt", digest("stale"), "a", "b"), "stale-"+id)
			c.call("computer.workspace.read", c.target(map[string]any{"workspaceId": c.folder, "relativePath": "absent"}), "")
			c.ok("computer.workspace.search", c.target(map[string]any{"workspaceId": c.folder, "relativePath": ".", "pattern": "status"}), "")
			run("run-"+id, "head -c 100000 /dev/zero")
		}
		e.close(c, "stop-"+strconv.Itoa(asked))
		e.push(fx.standIn(t), false)
		if got := e.starts("start", "start-"+strconv.Itoa(asked)); got != "done" {
			t.Fatal("the start after a Stop:", got)
		}
		c = e.joins()
		c.discover()
	}

	// held is what may not grow: the engine's open descriptors, its processes
	// and the files of the folders that keep a state and no history.
	held := func() (descriptorsOpen, processes, zombies, files int) {
		pid := e.command.Process.Pid
		descriptorsOpen, _ = descriptors(pid)
		processes, zombies = children(pid)
		for _, folder := range []string{"go-core/chat", "go-core/computer", "secure-mcp-connector/runtime"} {
			_ = filepath.WalkDir(filepath.Join(fx.state, folder), func(path string, entry fs.DirEntry, err error) error {
				switch {
				case err != nil:
				case entry.IsDir() && entry.Name() == "mutations":
					return fs.SkipDir
				case !entry.IsDir():
					files++
				}
				return nil
			})
		}
		return
	}

	turn()
	open, processes, _, files := held()
	for range 5 {
		turn()
	}
	// A connection that was closed is let go a moment later.
	until(t, "the descriptors and processes of the first turn", func() bool {
		nowOpen, nowProcesses, zombies, _ := held()
		return nowOpen <= open && nowProcesses <= processes && zombies == 0
	})
	if _, _, _, now := held(); now != files {
		t.Fatalf("%d files of state after the first turn, %d after five more", files, now)
	}
}
