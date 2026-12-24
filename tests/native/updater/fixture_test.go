//go:build darwin

// Package updater holds the native lanes of the closed and live release
// updaters (run-closed-release-helper and run-live-release-helper). Each lane
// runs the REAL compiled apps/engine/cmd/farol entry as a child against disposable
// fixtures under the process temporary directory, and only when Root
// allocates it explicitly. Nothing here touches /Applications, an installed
// app, the running Farol or a real profile, except the explicitly allocated
// read-only shared-slot probe.
package updater

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	inputapp "github.com/legrch/farol/apps/engine/modules/release/app/services/input"
	protocolapp "github.com/legrch/farol/apps/engine/modules/release/app/services/protocol"
	"github.com/legrch/farol/apps/engine/modules/release/app/services/wait"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	inputnative "github.com/legrch/farol/apps/engine/modules/release/infra/native/input"
	protocolnative "github.com/legrch/farol/apps/engine/modules/release/infra/native/protocol"
	updaternative "github.com/legrch/farol/apps/engine/modules/release/infra/native/updater"
	"golang.org/x/sys/unix"
)

// Root alone enables these disposable process lanes. They are declared
// inherited-role fixtures, never production role authentication or helper
// selection. Every directory and actual Wait/diagnostic result is retained,
// including failure.
const closedHelperNativeEnv = "FAROL_CLOSED_HELPER_NATIVE"
const closedHelperNativeChildEnv = "FAROL_CLOSED_HELPER_NATIVE_CHILD"

// repositoryRoot is the module root, named explicitly from this file's own
// location so the lanes never depend on the working directory.
var repositoryRoot = func() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		panic("repository root unavailable")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
}()

const closedHelperEntryTestID = "11111111111111111111111111111111"

func closedHelperJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func closedHelperRequestFixture() map[string]any {
	return map[string]any{
		"schema": "farol.installed-update/1", "action": "apply", "home": "/disposable-fixture-home", "operationId": strings.Repeat("1", 32),
		"source": map[string]any{"digest": strings.Repeat("2", 64), "version": "source-version", "buildId": strings.Repeat("3", 64)},
		"target": map[string]any{"digest": strings.Repeat("4", 64), "version": "target-version", "buildId": strings.Repeat("5", 64)},
		"drain":  map[string]any{"status": "reconciled", "acceptedSource": strings.Repeat("3", 64), "acceptedTarget": strings.Repeat("5", 64)},
		"pid":    1234, "processStart": "opaque predecessor birth", "waitSeconds": 30, "relaunch": false, "installLocation": "legacy",
		"predecessor":   map[string]any{"kind": "confirmed_closed", "startedAt": "2026-10-16T12:00:00Z", "lastQuitSha256": strings.Repeat("6", 64), "stateIdentity": map[string]any{"device": "11", "inode": "12"}},
		"leaseIdentity": map[string]any{"device": "11", "inode": "13"},
	}
}
func closedHelperContinuation(r map[string]any) map[string]any {
	m := map[string]any{"schema": "farol.installed-update-continue/1"}
	for _, k := range []string{"operationId", "action", "source", "target", "pid", "processStart", "predecessor", "leaseIdentity"} {
		m[k] = r[k]
	}
	return m
}

type closedHelperNativeLease struct {
	Device, Inode  uint64
	Mode           uint32
	Size           int64
	Flags, FDFlags int
}

func closedHelperNativeSnapshot(file *os.File) (snapshot closedHelperNativeLease, err error) {
	raw, err := file.SyscallConn()
	if err != nil {
		return snapshot, err
	}
	var inner error
	err = raw.Control(func(fd uintptr) {
		var st unix.Stat_t
		if inner = unix.Fstat(int(fd), &st); inner != nil {
			return
		}
		var flags, fdflags int
		flags, inner = unix.FcntlInt(fd, unix.F_GETFL, 0)
		if inner != nil {
			return
		}
		fdflags, inner = unix.FcntlInt(fd, unix.F_GETFD, 0)
		if inner != nil {
			return
		}
		snapshot = closedHelperNativeLease{uint64(st.Dev), uint64(st.Ino), uint32(st.Mode), st.Size, flags, fdflags}
	})
	return snapshot, errors.Join(err, inner)
}
func closedHelperNativeIdentity(file *os.File) (map[string]any, error) {
	st, err := closedHelperNativeSnapshot(file)
	return map[string]any{"device": fmt.Sprint(st.Device), "inode": fmt.Sprint(st.Inode)}, err
}

type closedHelperNativeCommand struct {
	cmd            *exec.Cmd
	stdout, stderr bytes.Buffer
	name, dir      string
	waited         bool
	waitBudget     time.Duration
	traceStall     bool
}

func (c *closedHelperNativeCommand) wait(t *testing.T) error {
	t.Helper()
	budget := c.waitBudget
	if budget == 0 {
		budget = 8 * time.Second
	}
	if c.traceStall {
		timer := time.AfterFunc(budget/2, func() { _ = c.cmd.Process.Signal(unix.SIGQUIT) })
		defer timer.Stop()
	}
	done := make(chan error, 1)
	go func() { done <- c.cmd.Wait() }()
	var err error
	forced := false
	select {
	case err = <-done:
	case <-time.After(budget):
		forced = true
		killErr := c.cmd.Process.Kill() // The exact retained fixture child only.
		err = errors.Join(<-done, killErr, errors.New("fixture forced cleanup; not accepted"))
	}
	c.waited = true
	for suffix, data := range map[string][]byte{"stdout": c.stdout.Bytes(), "stderr": c.stderr.Bytes()} {
		if e := os.WriteFile(filepath.Join(c.dir, c.name+"."+suffix), data, 0600); e != nil {
			t.Error(e)
		}
	}
	receipt := map[string]any{"actualWaitReturned": true, "pid": c.cmd.Process.Pid, "forcedCleanup": forced, "diagnosticProducersJoinedByWait": err == nil, "at": time.Now().UTC().Format(time.RFC3339Nano)}
	if c.cmd.ProcessState != nil {
		receipt["exited"] = c.cmd.ProcessState.Exited()
		receipt["exitCode"] = c.cmd.ProcessState.ExitCode()
	}
	if err != nil {
		receipt["error"] = err.Error()
	}
	b, _ := json.MarshalIndent(receipt, "", "  ")
	if e := os.WriteFile(filepath.Join(c.dir, c.name+".wait.json"), append(b, '\n'), 0600); e != nil {
		t.Error(e)
	}
	return err
}
func closedHelperNativeStart(t *testing.T, dir, name, mode string, extra []*os.File) (*closedHelperNativeCommand, io.WriteCloser, error) {
	t.Helper()
	// Only the scratch predecessor is spawned here; the inherited-custody child
	// lane lives beside the updater's own composition
	// (apps/engine/modules/release/app/services/updater/updater_test.go).
	if mode != "predecessor" || extra != nil {
		return nil, nil, errors.New("only the scratch predecessor is spawned here")
	}
	c := &closedHelperNativeCommand{name: name, dir: dir}
	c.cmd = exec.Command("/bin/cat")
	c.cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C.UTF-8", closedHelperNativeEnv + "=1", closedHelperNativeChildEnv + "=" + mode}
	c.cmd.Dir = dir
	c.cmd.WaitDelay = time.Second
	c.cmd.Stdout = &c.stdout
	c.cmd.Stderr = &c.stderr
	stdin, err := c.cmd.StdinPipe()
	if err != nil {
		return nil, nil, err
	}
	if err = c.cmd.Start(); err != nil {
		_ = stdin.Close()
		return nil, nil, err
	}
	t.Cleanup(func() {
		if c.waited {
			return
		}
		_ = stdin.Close()
		// Closing only our input first permits the original child to return.
		// The bounded wait owns any necessary exact-child signal and records it.
		waitErr := c.wait(t)
		t.Error("fixture ended through abnormal retained-handle cleanup", waitErr)
	})
	return c, stdin, nil
}
func closedHelperNativeContention(path string) error {
	contender, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	raw, err := contender.SyscallConn()
	var lockErr error
	if err == nil {
		err = raw.Control(func(fd uintptr) { lockErr = unix.Flock(int(fd), unix.LOCK_EX|unix.LOCK_NB) })
	}
	closeErr := contender.Close()
	if lockErr != unix.EWOULDBLOCK && lockErr != unix.EAGAIN {
		return errors.Join(err, closeErr, errors.New("borrowed exclusive lock was not held"))
	}
	return errors.Join(err, closeErr)
}

// wantRefusedFrame is the exact frame the existing protocol owner builds.
func wantRefusedFrame(t *testing.T, input []byte, code string) []byte {
	t.Helper()
	protocol, err := protocolapp.Binder{Parser: inputapp.NewRequests(inputnative.JSONDecoder{}), Codec: protocolnative.JSONCodec{}}.Bind(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	want, err := protocol.BuildHandoff(context.Background(), protocolapp.Refused, &code)
	if err != nil || len(want) == 0 {
		t.Fatal("refused frame", err)
	}
	return want
}

// measureSelf is the live updater's own self measurement: this process,
// observed once through its own probe and the process-wait owner.
func measureSelf(ctx context.Context, until time.Time) (release.HelperSelfIdentity, error) {
	pid, probe, err := updaternative.Custody{}.Self()
	if err != nil {
		return release.HelperSelfIdentity{}, err
	}
	return wait.Waits{}.Measure(ctx, until, pid, probe, updaternative.Clock{})
}

func refusalLine(phase, code string) string {
	return `{"phase": "` + phase + `", "error": "` + code + `", "operationId": "` + closedHelperEntryTestID + `"}` + "\n"
}
