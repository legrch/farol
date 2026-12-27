//go:build darwin

package updater

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	inputapp "github.com/legrch/farol/apps/engine/modules/release/app/services/input"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	desktopnative "github.com/legrch/farol/apps/engine/modules/release/infra/native/desktop"
	inputnative "github.com/legrch/farol/apps/engine/modules/release/infra/native/input"
)

// engineRoleEnv names the fixture folder and turns the test binary into the
// engine of the launcher witness, before testing starts any test.
const engineRoleEnv = "FAROL_TEST_ENGINE_ROLE"

func TestMain(m *testing.M) {
	if root := os.Getenv(engineRoleEnv); root != "" {
		if err := engineRole(root); err != nil {
			// A failed engine leaves the helper as it is.
			if f, e := os.OpenFile(filepath.Join(root, "fixture-error"), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0600); e == nil {
				_, _ = fmt.Fprintln(f, "engine:", err)
				_ = f.Close()
			}
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// engineRole does the engine's part of one launch: it starts the live helper as
// production does, has the launcher keep it over the two descriptors that the
// desktop passed on, and only then asks the helper. It leaves the helper running.
func engineRole(root string) error {
	// First: until then a child of this process would inherit the pipes.
	lifetime := desktopnative.Inherited([2]int{4, 5})
	data, err := os.ReadFile(filepath.Join(root, "plan.json"))
	if err != nil {
		return err
	}
	var plan struct {
		Binary  string          `json:"binary"`
		Request json.RawMessage `json:"request"`
	}
	if err = json.Unmarshal(data, &plan); err != nil {
		return err
	}
	parsed, err := inputapp.NewRequests(inputnative.JSONDecoder{}).Parse(context.Background(), plan.Request)
	if err != nil {
		return err
	}
	create := func(name string) (*os.File, error) {
		return os.OpenFile(filepath.Join(root, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	}
	out, err := create("terminal.json")
	if err != nil {
		return err
	}
	diagnostics, err := create("helper.stderr")
	if err != nil {
		return err
	}
	requestRead, requestWrite, err := os.Pipe()
	if err != nil {
		return err
	}
	ackRead, ackWrite, err := os.Pipe()
	if err != nil {
		return err
	}
	command := exec.Command(plan.Binary, "run-live-release-helper")
	command.Dir = "/"
	command.Env = []string{"LANG=C.UTF-8", "PATH=/usr/bin:/bin"}
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	command.ExtraFiles = []*os.File{requestRead, ackWrite}
	command.Stdout, command.Stderr = out, diagnostics
	if err = command.Start(); err != nil {
		return err
	}
	if err = errors.Join(requestRead.Close(), ackWrite.Close(), out.Close(), diagnostics.Close()); err != nil {
		return err
	}
	ps := exec.Command("/bin/ps", "-p", fmt.Sprint(command.Process.Pid), "-o", "lstart=")
	ps.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C"}
	start, err := ps.Output()
	if err != nil {
		return err
	}
	helper := release.HelperSelfIdentity{PID: int64(command.Process.Pid), ProcessStart: strings.TrimSpace(string(start))}
	identity, err := json.Marshal(map[string]any{"pid": helper.PID, "processStart": helper.ProcessStart})
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(root, "helper.json"), identity, 0600); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err = lifetime.Retain(ctx, parsed, helper); err != nil {
		return err
	}
	_, err = requestWrite.Write(append([]byte(plan.Request), '\n'))
	if err = errors.Join(err, requestWrite.Close()); err != nil {
		return err
	}
	if err = ackRead.SetReadDeadline(time.Now().Add(60 * time.Second)); err != nil {
		return err
	}
	frame, err := io.ReadAll(ackRead)
	if err != nil {
		return err
	}
	if !json.Valid(frame) {
		return fmt.Errorf("helper answered %q", frame)
	}
	return os.WriteFile(filepath.Join(root, "frame.json"), frame, 0600)
}

// The engine role alone, without LaunchServices or Electron: this test is the
// launcher on two plain pipes, and a shell script stands in for the helper.
func TestEngineRoleKeepsTheHelperBeforeItAsks(t *testing.T) {
	for _, echoed := range []bool{true, false} {
		name := "echoed"
		if !echoed {
			name = "another echo"
		}
		t.Run(name, func(t *testing.T) { engineRoleWitness(t, echoed) })
	}
}

func engineRoleWitness(t *testing.T, echoed bool) {
	root := t.TempDir()
	read := func(name string) string { return execNativeRead(t, filepath.Join(root, name)) }
	// Waits for release only after its engine is gone, at most ten seconds.
	const script = `#!/bin/sh
trap '' PIPE
dir=$(/usr/bin/dirname "$0")
/bin/cat <&3
echo '{"phase":"waiting_for_exit"}' >&4
exec 4>&-
n=0
while [ ! -e "$dir/release" ] && [ $n -lt 200 ]; do /bin/sleep 0.05; n=$((n+1)); done
echo ended > "$dir/ended"
`
	stand := filepath.Join(root, "helper")
	if err := os.WriteFile(stand, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	request := closedHelperRequestFixture()
	plan := closedHelperJSON(t, map[string]any{"binary": stand, "request": request})
	if err := os.WriteFile(filepath.Join(root, "plan.json"), plan, 0600); err != nil {
		t.Fatal(err)
	}
	frames, send, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer frames.Close()
	receive, echo, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	engine := exec.CommandContext(ctx, self)
	engine.Env = []string{"PATH=/usr/bin:/bin", "LANG=C.UTF-8", engineRoleEnv + "=" + root}
	engine.ExtraFiles = []*os.File{nil, send, receive} // fd 4 and 5
	if err = engine.Start(); err != nil {
		t.Fatal(err)
	}
	send.Close()
	receive.Close()
	if err = frames.SetReadDeadline(time.Now().Add(20 * time.Second)); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(frames).ReadBytes('\n')
	if err != nil {
		t.Fatal(err, engine.Wait())
	}
	var frame struct {
		Helper struct {
			PID   int64  `json:"pid"`
			Start string `json:"processStart"`
		} `json:"helper"`
	}
	var helper struct {
		PID   int64  `json:"pid"`
		Start string `json:"processStart"`
	}
	if json.Unmarshal(line, &frame) != nil || json.Unmarshal([]byte(read("helper.json")), &helper) != nil || helper.PID <= 1 || helper.Start == "" || frame.Helper != helper {
		t.Fatalf("not the helper: %s %+v", line, helper)
	}
	time.Sleep(100 * time.Millisecond)
	if asked := read("terminal.json"); asked != "" {
		t.Fatal("asked before the launcher kept the helper: ", asked)
	}
	if !echoed {
		line[0] = '['
	}
	if _, err = echo.Write(line); err != nil {
		t.Fatal(err)
	}
	err = engine.Wait()
	// The engine is gone and the helper still waits: nothing ended it, unless it
	// was never asked and so left by itself.
	if echoed {
		if err != nil || syscall.Kill(int(helper.PID), 0) != nil {
			t.Fatal("engine or helper failed", err)
		}
		if got := read("frame.json"); got != "{\"phase\":\"waiting_for_exit\"}\n" {
			t.Fatalf("acknowledgement %q", got)
		}
	} else if err == nil || !strings.Contains(read("fixture-error"), "desktop_lifetime_binding_unknown") {
		t.Fatal("engine accepted another echo", err)
	}
	if err = os.WriteFile(filepath.Join(root, "release"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(15 * time.Second)
	for _, e := os.Stat(filepath.Join(root, "ended")); e != nil; _, e = os.Stat(filepath.Join(root, "ended")) {
		if time.Now().After(until) {
			t.Fatal("stand-in helper did not end by itself")
		}
		time.Sleep(10 * time.Millisecond)
	}
	asked := read("terminal.json")
	if echoed {
		var sent map[string]any
		if json.Unmarshal([]byte(asked), &sent) != nil || sent["operationId"] != request["operationId"] {
			t.Fatal("helper did not get the request: ", asked)
		}
	} else if asked != "" {
		t.Fatal("asked a helper that nobody keeps: ", asked)
	}
}
