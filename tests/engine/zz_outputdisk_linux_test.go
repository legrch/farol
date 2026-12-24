package engine

import (
	"encoding/json"
	"io/fs"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

func journal(t *testing.T, fx *fixture) (files int, bytes int64) {
	t.Helper()
	must(t, filepath.WalkDir(filepath.Join(fx.profile, "computer", "mutations"), func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		files, bytes = files+1, bytes+info.Size()
		return nil
	}))
	return
}

// tried runs a command without requiring anything of it and says what came back.
func tried(t *testing.T, c *connector, operation, line string) string {
	t.Helper()
	start := c.call("computer.process.start", wire.ComputerConnectorProcessStart{Execution: c.opened.Execution, CallId: c.callID(),
		WorkspaceId: c.folder, RelativeCwd: ".", Command: line}, operation)
	if start.Status != "ok" {
		return "start " + start.Status + " " + value(start.Code)
	}
	var command wire.ComputerConnectorProcessStarted
	must(t, json.Unmarshal(start.Data, &command))
	return "start ok; " + looked(t, c, operation, command.Handle)
}

func looked(t *testing.T, c *connector, operation, handle string) string {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		o := c.call("computer.process.read", wire.ComputerConnectorProcessRead{Execution: c.opened.Execution, CallId: c.callID(),
			OperationId: operation, Handle: handle, StdoutOffset: "0", StderrOffset: "0"}, "")
		if o.Status != "ok" {
			return "read " + o.Status + " " + value(o.Code)
		}
		var r wire.ComputerConnectorProcessResult
		must(t, json.Unmarshal(o.Data, &r))
		if r.State != "running" || time.Now().After(deadline) {
			return "read ok state=" + r.State + " stdoutBytes=" + r.StdoutBytes + " window=" + strconv.Itoa(len(r.StdoutBase64))
		}
	}
}

func TestProbeOutputRestart(t *testing.T) {
	fx, e, c := shell(t)
	var handle string
	done := 0
	for _, count := range []int{1, 16, 48, 96} {
		for done < count {
			operation := "big-" + strconv.Itoa(done)
			if done == 0 {
				start := c.ok("computer.process.start", wire.ComputerConnectorProcessStart{Execution: c.opened.Execution, CallId: c.callID(),
					WorkspaceId: c.folder, RelativeCwd: ".", Command: "head -c 4194304 /dev/zero"}, operation)
				var command wire.ComputerConnectorProcessStarted
				must(t, json.Unmarshal(start.Data, &command))
				handle = command.Handle
				looked(t, c, operation, handle)
			} else {
				_, _, _ = ended(t, c, operation, "head -c 4194304 /dev/zero")
			}
			done++
		}
		files, bytes := journal(t, fx)
		e.kill(t)
		began := time.Now()
		e = fx.start(t)
		started := time.Since(began)
		state, _ := e.publish("publish-" + strconv.Itoa(count))
		began = time.Now()
		c = e.reconnect()
		connected := time.Since(began)
		c.discover()
		began = time.Now()
		old := looked(t, c, "big-0", handle)
		t.Logf("RESTART commands=%d files=%d bytes=%d engine=%s served=%s connector=%s old=%s in %s", count, files, bytes, started, state.Served, connected, old, time.Since(began))
	}
}

func shell(t *testing.T) (*fixture, *engine, *connector) {
	t.Helper()
	fx := newFixture(t)
	e := fx.start(t)
	e.approve(fx.workspace, "write")
	allowCommands(e)
	c := e.connect()
	c.discover()
	return fx, e, c
}
