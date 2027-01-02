//go:build linux

package engine

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// An engine that lives for weeks may not keep, for each thing it was asked, a
// descriptor, a process, a private directory of a command or of a connector
// session, or a file of state that holds no history. The log, the mutation
// records and the markers of past sessions are history and are not counted here;
// soak_linux_test.go measures all of it over a long run.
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
				wire.ComputerConnectorProcessRead{
					Execution:    c.opened.Execution,
					CallId:       c.callID(),
					OperationId:  name,
					Handle:       handle,
					StdoutOffset: "0",
					StderrOffset: "0",
				}, ""))
			return read.State != "running"
		})
	}
	// turn is ten operations of each kind, and the next connector session.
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
			c.call("computer.workspace.read", c.target(map[string]any{
				"workspaceId":  c.folder,
				"relativePath": "absent",
			}), "")
			c.ok("computer.workspace.search", c.target(map[string]any{
				"workspaceId":  c.folder,
				"relativePath": ".",
				"pattern":      "status",
			}), "")
			run("run-"+id, `echo "$TMPDIR" >>scratches; head -c 100000 /dev/zero`)
		}
		e.close(c, "stop-"+strconv.Itoa(asked))
		e.push(fx.standIn(t), false)
		if got := e.starts("start", "start-"+strconv.Itoa(asked)); got != "done" {
			t.Fatal("the start after a Stop:", got)
		}
		c = e.joins()
		c.discover()
	}

	// held is what of the engine's process may not grow.
	held := func() (descriptorsOpen, processes, zombies int) {
		pid := e.command.Process.Pid
		descriptorsOpen, _ = descriptors(pid)
		processes, zombies = children(pid)
		return
	}
	// files counts the folders that keep a state and no history. Each holds some,
	// so that a folder which moved does not pass for one that did not grow.
	files := func() (count [2]int) {
		t.Helper()
		for i, folder := range []string{"go-core/computer", "secure-mcp-connector/runtime"} {
			must(t, filepath.WalkDir(filepath.Join(fx.state, folder), func(path string, entry fs.DirEntry, err error) error {
				switch {
				case err != nil:
					return err
				case entry.IsDir() && entry.Name() == "mutations":
					return fs.SkipDir
				case !entry.IsDir():
					count[i]++
				}
				return nil
			}))
			if count[i] == 0 {
				t.Fatal("nothing is kept in " + folder)
			}
		}
		return
	}
	// settled is what the engine holds once two readings a moment apart agree.
	settled := func() (descriptorsOpen, processes int) {
		t.Helper()
		var last [3]int
		until(t, "an engine at rest", func() bool {
			time.Sleep(100 * time.Millisecond)
			open, running, zombies := held()
			now := [3]int{open, running, zombies}
			same := now == last && zombies == 0
			last = now
			return same
		})
		return last[0], last[1]
	}

	turn()
	open, processes := settled()
	kept := files()
	for range 5 {
		turn()
	}
	// A connection that was closed is let go a moment later.
	until(t, "the descriptors and processes of the first turn", func() bool {
		nowOpen, nowProcesses, zombies := held()
		return nowOpen <= open && nowProcesses <= processes && zombies == 0
	})
	if now := files(); now != kept {
		t.Fatalf("%v files of state after the first turn, %v after five more", kept, now)
	}
	// A confirmed Stop takes its connector session's private directory with it;
	// only the session that is still open has one.
	contracts := slices.Compact(fx.contracts(t))
	if len(contracts) < 2 {
		t.Fatal("no connector session was stopped:", contracts)
	}
	for n, contract := range contracts {
		private := filepath.Dir(contract)
		if !strings.HasPrefix(private, "/tmp/farol-mcp-") {
			t.Fatal("a connector session's private directory:", private)
		}
		if _, err := os.Lstat(private); errors.Is(err, fs.ErrNotExist) != (n < len(contracts)-1) {
			t.Fatalf("the private directory of session %d of %d: %v", n+1, len(contracts), err)
		}
	}
	// Every command's private directory is gone with it: these are this run's.
	named, err := os.ReadFile(filepath.Join(fx.workspace, "scratches"))
	must(t, err)
	scratches := strings.Fields(string(named))
	if len(scratches) != asked {
		t.Fatalf("%d commands named their directory, %d were run", len(scratches), asked)
	}
	for _, scratch := range scratches {
		if !strings.HasPrefix(scratch, "/tmp/farol-shell-") {
			t.Fatal("a command's private directory:", scratch)
		}
		until(t, "the removal of "+scratch, func() bool {
			_, err := os.Lstat(scratch)
			return errors.Is(err, fs.ErrNotExist)
		})
	}
}
