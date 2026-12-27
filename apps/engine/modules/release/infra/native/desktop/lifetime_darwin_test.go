//go:build darwin

package desktop

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	desktopapp "github.com/legrch/farol/apps/engine/modules/release/app/services/desktop"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"golang.org/x/sys/unix"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestLifetimeObservationFailureHoldsUntilExplicitTermination(t *testing.T) {
	signals := make(chan os.Signal, 1)
	terminal := make(chan int, 1)
	var diagnostics bytes.Buffer
	started := make(chan struct{})
	go func() { close(started); terminal <- holdUncertain(nil, true, signals, &diagnostics) }()
	<-started
	select {
	case code := <-terminal:
		t.Fatalf("observation failure released custody: %d", code)
	default:
	}
	// This is a channel value, never a signal to the test/host process.
	signals <- syscall.SIGTERM
	if code := <-terminal; code != 143 {
		t.Fatalf("explicit abort code: %d", code)
	}
	if !strings.Contains(diagnostics.String(), "lifetime_held_until_explicit_termination") {
		t.Fatal(diagnostics.String())
	}
}

// Subprocess actors exercise the production lifetime loop with real native
// process events. They have no LaunchServices, updater, profile or GUI claim.
func TestLifetimeActor(t *testing.T) {
	role := os.Getenv("FAROL_LIFETIME_TEST_ACTOR")
	if role == "" {
		return
	}
	root := os.Getenv("FAROL_LIFETIME_TEST_ROOT")
	executable, _ := os.Executable()
	actor := func(role string) *exec.Cmd {
		c := exec.Command(executable, "-test.run=^TestLifetimeActor$")
		c.Env = append(withoutActorEnvironment(os.Environ()), "FAROL_LIFETIME_TEST_ACTOR="+role, "FAROL_LIFETIME_TEST_ROOT="+root)
		c.Stdout, c.Stderr = os.Stdout, os.Stderr
		return c
	}
	if role == "diagnostics" {
		diagnostics, release := nonFatalDiagnostics(os.Stderr)
		_, _ = io.WriteString(diagnostics, "closed diagnostic observer\n")
		release()
		os.Exit(0)
	}
	if role == "helper" {
		// What this process inherited beyond its standard streams.
		var leaked []string
		for fd := 3; fd < 64; fd++ {
			var is unix.Stat_t
			if unix.Fstat(fd, &is) == nil && is.Mode&unix.S_IFMT == unix.S_IFIFO {
				leaked = append(leaked, strconv.Itoa(fd))
			}
		}
		if os.WriteFile(filepath.Join(root, "helper-pipes"), []byte(strings.Join(leaked, ",")), 0600) != nil {
			os.Exit(70)
		}
		q, err := unix.Kqueue()
		if err != nil {
			os.Exit(71)
		}
		defer unix.Close(q)
		for _, name := range []string{"DESKTOP", "ENGINE"} {
			pid, _ := strconv.Atoi(os.Getenv("FAROL_LIFETIME_TEST_" + name))
			if arm(q, pid) != nil {
				os.Exit(72)
			}
		}
		if os.WriteFile(filepath.Join(root, "helper-armed"), nil, 0600) != nil {
			os.Exit(73)
		}
		for range 2 {
			var event [1]unix.Kevent_t
			until := unix.NsecToTimespec(int64(5 * time.Second))
			n, err := observed(q, event[:], &until)
			if err != nil || n != 1 || event[0].Fflags&unix.NOTE_EXIT == 0 {
				os.Exit(74)
			}
		}
		// Test-only delayed completion discriminates a real guardian from an
		// exec launcher. Production lifetime never depends on this sleep.
		time.Sleep(80 * time.Millisecond)
		if os.WriteFile(filepath.Join(root, "helper-finished"), nil, 0600) != nil {
			os.Exit(75)
		}
		os.Exit(0)
	}
	if role == "engine" {
		// Its descriptors 4 and 5 are the desktop's 7 and 8.
		send, receive := os.NewFile(4, "metadata"), os.NewFile(5, "ack")
		var channel *Channel
		lost := os.Getenv("FAROL_LIFETIME_TEST_DROP_ACK") == "1"
		if lost {
			unix.CloseOnExec(4)
			receive.Close()
		} else if channel = NewChannel(send, receive); !channel.Available() {
			os.Exit(86)
		}
		helper := actor("helper")
		helper.Env = append(helper.Env, fmt.Sprintf("FAROL_LIFETIME_TEST_DESKTOP=%d", os.Getppid()), fmt.Sprintf("FAROL_LIFETIME_TEST_ENGINE=%d", os.Getpid()))
		if helper.Start() != nil {
			os.Exit(76)
		}
		until := time.Now().Add(3 * time.Second)
		await := func(name string, code int) {
			for {
				if _, err := os.Stat(filepath.Join(root, name)); err == nil {
					return
				}
				if time.Now().After(until) {
					os.Exit(code)
				}
				time.Sleep(time.Millisecond)
			}
		}
		await("helper-armed", 77)
		desktop, _ := snapshot(os.Getppid())
		h, err := snapshot(helper.Process.Pid)
		if err != nil {
			os.Exit(87)
		}
		request, child := launchOf(bindingOf(desktop, h))
		if lost {
			frame, _ := bindingFrame(request, child, until)
			if _, err := send.Write(frame); err != nil {
				os.Exit(78)
			}
			await("ack-lost", 84)
			os.Exit(0)
		}
		ctx, cancel := context.WithDeadline(context.Background(), until)
		defer cancel()
		if channel.Retain(ctx, request, child) != nil || !channel.Available() {
			os.Exit(79)
		}
		// The helper outlives this engine too.
		os.Exit(0)
	}
	if role == "desktop" {
		engine := actor("engine")
		engine.Env = append(engine.Env, "FAROL_LIFETIME_TEST_DROP_ACK="+os.Getenv("FAROL_LIFETIME_TEST_DROP_ACK"))
		metadata, ack := os.NewFile(7, "metadata"), os.NewFile(8, "ack")
		// libuv starts a child with its stdio table only.
		unix.CloseOnExec(7)
		unix.CloseOnExec(8)
		engine.ExtraFiles = []*os.File{nil, metadata, ack}
		if engine.Start() != nil {
			os.Exit(88)
		}
		if os.Getenv("FAROL_LIFETIME_TEST_DROP_ACK") == "1" {
			ack.Close()
		}
		if engine.Wait() != nil {
			os.Exit(89)
		}
		// The desktop still announces its own Quit after the engine is gone.
		if _, err := metadata.Write(append(quitFrame, '\n')); err != nil && os.Getenv("FAROL_LIFETIME_TEST_DROP_ACK") != "1" {
			os.Exit(90)
		}
		os.Exit(0)
	}
	if role == "parent" {
		// An engine that only starts /bin/cat, names it and ends with its input.
		stdin := os.NewFile(3, "helper-input")
		c := exec.Command("/bin/cat")
		c.Stdin = stdin
		unix.CloseOnExec(3)
		if c.Start() != nil {
			os.Exit(91)
		}
		fmt.Println(c.Process.Pid)
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}
	if strings.HasPrefix(role, "quit-desktop-") {
		// A desktop that announces (or not) a drained Quit, then either hangs
		// ignoring SIGTERM like a stuck exit teardown, or exits on its own.
		signal.Ignore(syscall.SIGTERM)
		metadata := os.NewFile(7, "metadata")
		switch role {
		case "quit-desktop-silent":
		case "quit-desktop-truncated":
			// Body without its newline, then the channel closes: never a frame.
			_, _ = metadata.Write(quitFrame)
			metadata.Close()
		case "quit-desktop-badframe":
			// An invalid line first, then the exact quit frame, in one write: the
			// first invalid line closes admission, so the frame must not count.
			_, _ = metadata.Write(append(append([]byte("not-a-binding\n"), quitFrame...), '\n'))
		case "quit-desktop-crlf":
			_, _ = metadata.Write(append(append([]byte(nil), quitFrame...), '\r', '\n'))
		default:
			if _, err := metadata.Write(append(quitFrame, '\n')); err != nil {
				os.Exit(85)
			}
		}
		// Witness for the test clock: written after the frame (or its absence).
		_ = os.WriteFile(filepath.Join(root, "announced"), nil, 0600)
		if role == "quit-desktop-hang" {
			// Proof of survival through most of the 1 s grace, written by the
			// desktop itself rather than inferred from guardian timing.
			time.Sleep(900 * time.Millisecond)
			_ = os.WriteFile(filepath.Join(root, "alive"), nil, 0600)
			time.Sleep(time.Hour)
		}
		if role == "quit-desktop-selfkill" || role == "quit-desktop-badframe" {
			// The desktop's own hard exit after a drained Quit.
			_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
			time.Sleep(time.Hour)
		}
		if role == "quit-desktop-truncated" || role == "quit-desktop-crlf" {
			time.Sleep(time.Hour)
		}
		// Announced: exit well inside the grace. Silent: outlive the grace, which
		// alone never authorizes a kill.
		if role == "quit-desktop-exit" {
			time.Sleep(50 * time.Millisecond)
			os.Exit(0)
		}
		// Silent: a stuck child that never announced a drained Quit. Elapsed
		// time alone must not kill it; the test ends it via the group.
		time.Sleep(time.Hour)
	}
	if strings.HasPrefix(role, "quit-guardian-") {
		quitExitGrace = time.Second
		if role == "quit-guardian-exit" {
			// Ample margin: a race-instrumented child exits slowly.
			quitExitGrace = 3 * time.Second
		}
		q, err := unix.Kqueue()
		if err != nil {
			os.Exit(80)
		}
		defer unix.Close(q)
		r, w, _ := os.Pipe()
		ar, aw, _ := os.Pipe()
		c := actor("quit-desktop-" + strings.TrimPrefix(role, "quit-guardian-"))
		c.ExtraFiles = []*os.File{nil, nil, nil, nil, w, ar}
		if c.Start() != nil {
			os.Exit(81)
		}
		w.Close()
		ar.Close()
		desktop, err := snapshot(c.Process.Pid)
		if err != nil || arm(q, c.Process.Pid) != nil {
			c.Process.Kill()
			c.Wait()
			os.Exit(82)
		}
		os.Exit(hold(c, desktop, q, r, aw, os.Stderr, desktopapp.Valid))
	}
	if role == "guardian" || role == "guardian-lost-ack" || role == "guardian-closed-diagnostics" {
		q, err := unix.Kqueue()
		if err != nil {
			os.Exit(80)
		}
		defer unix.Close(q)
		r, w, _ := os.Pipe()
		ar, aw, _ := os.Pipe()
		defer r.Close()
		defer aw.Close()
		c := actor("desktop")
		if role == "guardian-lost-ack" {
			c.Env = append(c.Env, "FAROL_LIFETIME_TEST_DROP_ACK=1")
		}
		c.ExtraFiles = []*os.File{nil, nil, nil, nil, w, ar}
		if c.Start() != nil {
			os.Exit(81)
		}
		w.Close()
		ar.Close()
		desktop, err := snapshot(c.Process.Pid)
		if err != nil || arm(q, c.Process.Pid) != nil {
			c.Process.Kill()
			c.Wait()
			os.Exit(82)
		}
		var diagnostics io.Writer = ackLossReporter{root: root}
		if role == "guardian-closed-diagnostics" {
			diagnostics = os.Stderr
		}
		os.Exit(hold(c, desktop, q, r, aw, diagnostics, desktopapp.Valid))
	}
	os.Exit(83)
}

type ackLossReporter struct{ root string }

func (w ackLossReporter) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte("desktop_launcher_ack_unknown")) {
		if err := os.WriteFile(filepath.Join(w.root, "ack-lost"), nil, 0600); err != nil {
			return 0, err
		}
	}
	return os.Stderr.Write(p)
}

func withoutActorEnvironment(env []string) []string {
	var out []string
	for _, v := range env {
		if !strings.HasPrefix(v, "FAROL_LIFETIME_TEST_ACTOR=") {
			out = append(out, v)
		}
	}
	return out
}

func TestLifetimeNativeGuardianWaitsForHelperAfterDesktopExit(t *testing.T) {
	testGuardianActor(t, "guardian")
}

func TestLifetimeNativeLostACKKeepsOriginalHelperCustody(t *testing.T) {
	testGuardianActor(t, "guardian-lost-ack")
}

func TestLifetimeNativeClosedDiagnosticsKeepsHelperCustody(t *testing.T) {
	testGuardianActor(t, "guardian-closed-diagnostics")
}

func TestLifetimeNativeClosedDiagnosticsDoesNotRaiseSIGPIPE(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	defer w.Close()
	executable, _ := os.Executable()
	c := exec.Command(executable, "-test.run=^TestLifetimeActor$")
	c.Env = append(os.Environ(), "FAROL_LIFETIME_TEST_ACTOR=diagnostics")
	c.Stderr = w
	if err := c.Run(); err != nil {
		t.Fatalf("closed diagnostics terminated the original child: %v", err)
	}
}

func testGuardianActor(t *testing.T, role string) {
	t.Helper()
	root, err := os.MkdirTemp("", "farol-lifetime-loop-")
	if err != nil {
		t.Fatal(err)
	}
	// Unknown actor cleanup retains its evidence, rather than deleting a live
	// actor's directory in t.TempDir teardown.
	t.Log("native actor evidence:", root)
	executable, _ := os.Executable()
	c := exec.Command(executable, "-test.run=^TestLifetimeActor$")
	c.Env = append(os.Environ(), "FAROL_LIFETIME_TEST_ACTOR="+role, "FAROL_LIFETIME_TEST_ROOT="+root)
	var out bytes.Buffer
	c.Stdout, c.Stderr = &out, &out
	if role == "guardian-closed-diagnostics" {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		r.Close()
		defer w.Close()
		c.Stderr = w
	}
	if err := c.Run(); err != nil {
		t.Fatalf("guardian actor: %v %s", err, out.String())
	}
	if _, err := os.Stat(filepath.Join(root, "helper-finished")); err != nil {
		t.Fatalf("guardian retired before helper: %v %s", err, out.String())
	}
	if leaked, err := os.ReadFile(filepath.Join(root, "helper-pipes")); err != nil || len(leaked) != 0 {
		t.Fatalf("the helper inherited the pipes %q: %v", leaked, err)
	}
	if role != "guardian-closed-diagnostics" && (!strings.Contains(out.String(), "desktop_launcher_desktop_exit") || !strings.Contains(out.String(), "desktop_launcher_helper_exit") || !strings.Contains(out.String(), "waitStatus=0")) {
		t.Fatal(out.String())
	}
	if role == "guardian-lost-ack" && !strings.Contains(out.String(), "desktop_launcher_ack_unknown") {
		t.Fatal("ACK loss was not observed", out.String())
	}
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
}

// observed waits for events, past the signals of the Go runtime.
func observed(queue int, events []unix.Kevent_t, timeout *unix.Timespec) (int, error) {
	for {
		n, err := unix.Kevent(queue, nil, events, timeout)
		if err != unix.EINTR {
			return n, err
		}
	}
}

// token is the ps start of a process as read in the zone at offset from UTC.
func token(p identity, offset int) string {
	return p.born().In(time.FixedZone("", offset)).Format("Mon Jan _2 15:04:05 2006")
}

// framed is the record the desktop would write for a binding.
func framed(b client.DesktopLifetimeBinding) frameBinding {
	return frameBinding{Schema: b.Schema, OperationID: b.OperationID, Action: b.Action, Location: b.Location,
		Source: frameBuild(b.Source), Target: frameBuild(b.Target),
		Predecessor: frameProcess(b.Predecessor), Helper: frameProcess(b.Helper), Deadline: b.Deadline}
}

func bindingOf(desktop, h identity) client.DesktopLifetimeBinding {
	return client.DesktopLifetimeBinding{Schema: "farol.desktop-helper-lifetime/1", OperationID: strings.Repeat("a", 32), Action: "apply", Location: "shared",
		Source:      client.DesktopLifetimeBuild{BuildID: strings.Repeat("b", 64), Digest: strings.Repeat("c", 64), Version: "0.5.2"},
		Target:      client.DesktopLifetimeBuild{BuildID: strings.Repeat("d", 64), Digest: strings.Repeat("e", 64), Version: "0.5.3"},
		Predecessor: client.DesktopLifetimeProcess{PID: desktop.pid, Start: token(desktop, 0)}, Helper: client.DesktopLifetimeProcess{PID: h.pid, Start: token(h, 0)}, Deadline: time.Now().Add(20 * time.Second).UnixMilli()}
}

// launchOf is the launch that the engine describes with this binding.
func launchOf(b client.DesktopLifetimeBinding) (release.HelperRequest, release.HelperSelfIdentity) {
	build := func(b client.DesktopLifetimeBuild) release.HelperBuild {
		return release.HelperBuild{BuildID: b.BuildID, Digest: b.Digest, Version: b.Version}
	}
	return release.HelperRequest{OperationID: b.OperationID, Action: b.Action, InstallLocation: &b.Location, Source: build(b.Source), Target: build(b.Target),
			PID: int64(b.Predecessor.PID), ProcessStart: b.Predecessor.Start},
		release.HelperSelfIdentity{PID: int64(b.Helper.PID), ProcessStart: b.Helper.Start}
}

func identified(t *testing.T, pid int) identity {
	t.Helper()
	is, err := snapshot(pid)
	if err != nil {
		t.Fatal(err)
	}
	return is
}

// family is a real engine of this process, which stands for the desktop, and a
// real helper of that engine. Each ends when its own input does.
type family struct {
	t                          *testing.T
	command                    *exec.Cmd
	engineInput, helperInput   *os.File
	desktop, engine, helper    identity
	engineEnded, helperRetired bool
}

func newFamily(t *testing.T) *family {
	t.Helper()
	pipe := func() (*os.File, *os.File) {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		return r, w
	}
	f := &family{t: t}
	engineRead, engineInput := pipe()
	helperRead, helperInput := pipe()
	names, output := pipe()
	defer names.Close()
	f.engineInput, f.helperInput = engineInput, helperInput
	executable, _ := os.Executable()
	f.command = exec.Command(executable, "-test.run=^TestLifetimeActor$")
	f.command.Env = append(withoutActorEnvironment(os.Environ()), "FAROL_LIFETIME_TEST_ACTOR=parent")
	f.command.Stdin, f.command.Stdout, f.command.ExtraFiles = engineRead, output, []*os.File{helperRead}
	if err := f.command.Start(); err != nil {
		t.Fatal(err)
	}
	engineRead.Close()
	helperRead.Close()
	output.Close()
	t.Cleanup(func() { f.endHelper(); f.endEngine() })
	line, err := bufio.NewReader(names).ReadString('\n')
	pid, parsed := strconv.Atoi(strings.TrimSpace(line))
	if err != nil || parsed != nil {
		t.Fatal(line, err, parsed)
	}
	f.desktop, f.engine, f.helper = identified(t, os.Getpid()), identified(t, f.command.Process.Pid), identified(t, pid)
	return f
}

func (f *family) endEngine() {
	if f.engineEnded {
		return
	}
	f.engineEnded = true
	f.engineInput.Close()
	if err := f.command.Wait(); err != nil {
		f.t.Error(err)
	}
}

// endHelper returns once the helper is gone or only waits for its engine.
func (f *family) endHelper() {
	if f.helperRetired {
		return
	}
	f.helperRetired = true
	f.helperInput.Close()
	if f.helper.pid == 0 {
		return
	}
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		p, err := unix.SysctlKinfoProc("kern.proc.pid", f.helper.pid)
		if err != nil || p == nil || int(p.Proc.P_pid) != f.helper.pid || p.Proc.P_stat == 5 /* SZOMB */ {
			return
		}
		if time.Now().After(end) {
			f.t.Error("a test helper was left", f.helper.pid)
			return
		}
	}
}

func child(t *testing.T) *exec.Cmd {
	t.Helper()
	c := exec.Command("/bin/cat")
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	c.Stdin = r
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	r.Close()
	t.Cleanup(func() {
		w.Close()
		if err := c.Wait(); err != nil {
			t.Error(err)
		}
	})
	return c
}

func testQueue(t *testing.T) (int, func(int) error) {
	t.Helper()
	queue, err := unix.Kqueue()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { unix.Close(queue) })
	return queue, func(pid int) error { return arm(queue, pid) }
}

// The frame the desktop writes, byte for byte. A frame parses only when it
// equals its own re-encoding, so this literal pins every name, its order and the
// escaping.
func TestLifetimeFrameGoldenBytes(t *testing.T) {
	const frame = `{"schema":"farol.desktop-helper-lifetime/1","operationId":"operation","action":"apply","installLocation":"shared",` +
		`"source":{"buildId":"source-build","digest":"source-digest","version":"0.5.2"},` +
		`"target":{"buildId":"target-build","digest":"target-digest","version":"0.5.3"},` +
		`"predecessor":{"pid":11,"processStart":"first \u003cstart\u003e"},"helper":{"pid":12,"processStart":"second start"},"deadlineAt":9007199254740993}`
	want := client.DesktopLifetimeBinding{Schema: "farol.desktop-helper-lifetime/1", OperationID: "operation", Action: "apply", Location: "shared",
		Source:      client.DesktopLifetimeBuild{BuildID: "source-build", Digest: "source-digest", Version: "0.5.2"},
		Target:      client.DesktopLifetimeBuild{BuildID: "target-build", Digest: "target-digest", Version: "0.5.3"},
		Predecessor: client.DesktopLifetimeProcess{PID: 11, Start: "first <start>"}, Helper: client.DesktopLifetimeProcess{PID: 12, Start: "second start"}, Deadline: 9007199254740993}
	var validated client.DesktopLifetimeBinding
	got, err := parse([]byte(frame), 11, 1, func(b client.DesktopLifetimeBinding, desktop int, now int64) bool {
		validated = b
		return desktop == 11 && now == 1
	})
	if err != nil || got != want || validated != want {
		t.Fatalf("frame no longer reads: %+v %+v %v", got, validated, err)
	}
	accept := func(client.DesktopLifetimeBinding, int, int64) bool { return true }
	// Nothing is omitted, so an empty value is still written and read.
	const empty = `{"schema":"","operationId":"","action":"","installLocation":"","source":{"buildId":"","digest":"","version":""},` +
		`"target":{"buildId":"","digest":"","version":""},"predecessor":{"pid":0,"processStart":""},"helper":{"pid":0,"processStart":""},"deadlineAt":0}`
	if zero, err := parse([]byte(empty), 11, 1, accept); err != nil || zero != (client.DesktopLifetimeBinding{}) {
		t.Fatalf("empty frame no longer reads: %+v %v", zero, err)
	}
	unescaped := strings.Replace(frame, `\u003cstart\u003e`, `<start>`, 1)
	if _, err := parse([]byte(unescaped), 11, 1, accept); !errors.Is(err, errBindingNoncanonical) {
		t.Fatal("unescaped frame accepted", err)
	}
}

func TestLifetimeCanonicalFrameAndDeadline(t *testing.T) {
	desktop := identified(t, os.Getpid())
	b := bindingOf(desktop, identified(t, child(t).Process.Pid))
	line, _ := json.Marshal(framed(b))
	if _, err := parse(line, desktop.pid, time.Now().UnixMilli(), desktopapp.Valid); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range [][]byte{
		append(append([]byte(nil), line...), line...),
		[]byte(strings.Replace(string(line), `"action":"apply"`, `"action":"apply","action":"apply"`, 1)),
		[]byte(strings.Replace(string(line), `"action":"apply"`, `"action":"apply","extra":1`, 1)),
		append(make([]byte, frameLimit), line...),
	} {
		if _, err := parse(invalid, desktop.pid, time.Now().UnixMilli(), desktopapp.Valid); err == nil {
			t.Fatal("malformed frame accepted")
		}
	}
	if _, err := parse(line, desktop.pid, b.Deadline, desktopapp.Valid); err == nil {
		t.Fatal("late binding accepted")
	}
}

// The end of the engine after the enrolment is no event and releases nothing;
// the end of the original helper is the one event.
func TestLifetimeNativeEnrollmentObservesOriginalTerminal(t *testing.T) {
	f := newFamily(t)
	queue, register := testQueue(t)
	if err := enroll(f.desktop, bindingOf(f.desktop, f.helper), register); err != nil {
		t.Fatal(err)
	}
	var events [1]unix.Kevent_t
	f.endEngine()
	timeout := unix.NsecToTimespec(int64(100 * time.Millisecond))
	if n, err := observed(queue, events[:], &timeout); err != nil || n != 0 {
		t.Fatalf("the end of the engine disturbed the custody: %d %v", n, err)
	}
	if adopted := identified(t, f.helper.pid); adopted.parent != 1 || adopted.micros != f.helper.micros {
		t.Fatalf("not the original helper: %+v", adopted)
	}
	f.endHelper()
	timeout = unix.NsecToTimespec(int64(time.Second))
	n, err := observed(queue, events[:], &timeout)
	if err != nil || n != 1 || int(events[0].Ident) != f.helper.pid || events[0].Fflags&unix.NOTE_EXIT == 0 {
		t.Fatalf("original terminal missing: %d %v", n, err)
	}
}

// The desktop reads its tokens after a zone change; the launcher keeps the zone
// it started in.
func TestLifetimeNativeEnrollmentReadsTokensOfAnotherZone(t *testing.T) {
	f := newFamily(t)
	_, register := testQueue(t)
	b := bindingOf(f.desktop, f.helper)
	b.Predecessor.Start, b.Helper.Start = token(f.desktop, -4*3600), token(f.helper, -4*3600)
	if err := enroll(f.desktop, b, register); err != nil {
		t.Fatal(err)
	}
}

func TestLifetimeNativeEnrollmentRefusesEveryOtherLineage(t *testing.T) {
	for _, tc := range []struct {
		name string
		want error
		edit func(*testing.T, *family, *client.DesktopLifetimeBinding)
	}{
		{"direct child of the desktop", errEngineChanged, func(t *testing.T, f *family, b *client.DesktopLifetimeBinding) {
			f2 := identified(t, child(t).Process.Pid)
			b.Helper = client.DesktopLifetimeProcess{PID: f2.pid, Start: token(f2, 0)}
		}},
		{"engine of a foreign parent", errEngineChanged, func(t *testing.T, f *family, b *client.DesktopLifetimeBinding) {
			f.desktop = identified(t, child(t).Process.Pid)
			b.Predecessor = client.DesktopLifetimeProcess{PID: f.desktop.pid, Start: token(f.desktop, 0)}
		}},
		{"engine that is the launcher", errEngineChanged, func(t *testing.T, f *family, b *client.DesktopLifetimeBinding) {
			// This process as the launcher, its own parent as the desktop.
			f.desktop = identified(t, os.Getppid())
			direct := identified(t, child(t).Process.Pid)
			b.Predecessor = client.DesktopLifetimeProcess{PID: f.desktop.pid, Start: token(f.desktop, 0)}
			b.Helper = client.DesktopLifetimeProcess{PID: direct.pid, Start: token(direct, 0)}
		}},
		{"helper without an engine", errEngineChanged, func(_ *testing.T, f *family, _ *client.DesktopLifetimeBinding) { f.endEngine() }},
		{"other helper start", errHelperChanged, func(_ *testing.T, _ *family, b *client.DesktopLifetimeBinding) { b.Helper.Start = "wrong" }},
		{"other desktop start", errPredecessorChanged, func(_ *testing.T, _ *family, b *client.DesktopLifetimeBinding) { b.Predecessor.Start = "wrong" }},
		{"other desktop microsecond", errPredecessorChanged, func(_ *testing.T, f *family, _ *client.DesktopLifetimeBinding) { f.desktop.micros++ }},
		{"other desktop parent", errPredecessorChanged, func(_ *testing.T, f *family, _ *client.DesktopLifetimeBinding) { f.desktop.parent++ }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFamily(t)
			b := bindingOf(f.desktop, f.helper)
			tc.edit(t, f, &b)
			registered := false
			if err := enroll(f.desktop, b, func(int) error { registered = true; return nil }); !errors.Is(err, tc.want) || registered {
				t.Fatalf("registered %v: %v", registered, err)
			}
		})
	}
}

// Each change comes between the two looks, while the helper is being registered.
func TestLifetimeNativeEnrollmentLooksAgain(t *testing.T) {
	for _, tc := range []struct {
		name  string
		want  error
		meant func(*family, *client.DesktopLifetimeBinding, func(int) error) error
	}{
		{"nothing", nil, func(f *family, _ *client.DesktopLifetimeBinding, register func(int) error) error {
			return register(f.helper.pid)
		}},
		{"engine ended", errEngineChanged, func(f *family, _ *client.DesktopLifetimeBinding, register func(int) error) error {
			err := register(f.helper.pid)
			f.endEngine()
			return err
		}},
		{"helper reaped", errHelperChanged, func(f *family, _ *client.DesktopLifetimeBinding, register func(int) error) error {
			err := register(f.helper.pid)
			f.endEngine()
			f.endHelper()
			// launchd reaps it.
			for end := time.Now().Add(time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
				if _, gone := snapshot(f.helper.pid); gone != nil {
					break
				}
			}
			return err
		}},
		{"deadline", errHelperChanged, func(f *family, b *client.DesktopLifetimeBinding, register func(int) error) error {
			time.Sleep(time.Until(time.UnixMilli(b.Deadline)))
			return register(f.helper.pid)
		}},
		{"no observer", errObservationUnavailable, func(*family, *client.DesktopLifetimeBinding, func(int) error) error { return errObservationUnavailable }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFamily(t)
			_, register := testQueue(t)
			b := bindingOf(f.desktop, f.helper)
			if tc.name == "deadline" {
				b.Deadline = time.Now().Add(50 * time.Millisecond).UnixMilli()
			}
			if err := enroll(f.desktop, b, func(int) error { return tc.meant(f, &b, register) }); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}

// A drained desktop that hangs in exit is killed by its own launcher after the
// grace; an announced or silent desktop that exits by itself is never killed,
// and a silent hang is never touched by elapsed time alone.
func TestLifetimeNativeQuitExitWatchdog(t *testing.T) {
	executable, _ := os.Executable()
	var lastRoot string
	run := func(role string, limit time.Duration) (string, error, time.Duration) {
		root := t.TempDir()
		lastRoot = root
		c := exec.Command(executable, "-test.run=^TestLifetimeActor$")
		c.Env = append(os.Environ(), "FAROL_LIFETIME_TEST_ACTOR="+role, "FAROL_LIFETIME_TEST_ROOT="+root)
		// Own group: the timeout path ends guardian and desktop together and
		// releases the inherited output pipe.
		c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		var out bytes.Buffer
		c.Stdout, c.Stderr = &out, &out
		start := time.Now()
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- c.Wait() }()
		announced := func() time.Duration {
			info, err := os.Stat(filepath.Join(root, "announced"))
			if err != nil {
				t.Fatalf("%s: desktop never reached its announcement: %s", role, out.String())
			}
			return time.Since(info.ModTime())
		}
		_ = start
		if limit == 0 {
			// Negative case: once the desktop has spoken (or stayed silent),
			// give the armed launcher three graces to misbehave, then end it.
			deadline := time.Now().Add(10 * time.Second)
			for {
				if _, err := os.Stat(filepath.Join(root, "announced")); err == nil {
					break
				}
				if time.Now().After(deadline) {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			limit = time.Until(time.Now().Add(3 * time.Second))
		}
		select {
		case err := <-done:
			return out.String(), err, announced()
		case <-time.After(limit):
			// Prefer a result that is already ready, which narrows the window
			// in which the group could have emptied and been recycled.
			select {
			case err := <-done:
				return out.String(), err, announced()
			default:
			}
			// Kill the whole guardian group: the silent hang must survive.
			_ = syscall.Kill(-c.Process.Pid, syscall.SIGKILL)
			_ = c.Process.Kill()
			<-done
			return out.String(), errors.New("timeout"), announced()
		}
	}
	out, err, took := run("quit-guardian-hang", 10*time.Second)
	hangRoot := lastRoot
	if err != nil || !strings.Contains(out, "desktop_launcher_quit_watchdog") || !regexp.MustCompile(`desktop_launcher_desktop_exit pid=[0-9]+ code=0\n`).MatchString(out) {
		t.Fatalf("hung drained desktop was not finished: %v\n%s", err, out)
	}
	_ = took
	if _, err := os.Stat(filepath.Join(hangRoot, "alive")); err != nil {
		t.Fatalf("the desktop was killed before most of the grace had passed: %v\n%s", err, out)
	}
	out, err, _ = run("quit-guardian-selfkill", 10*time.Second)
	if err != nil || strings.Contains(out, "quit_watchdog") || !regexp.MustCompile(`desktop_launcher_desktop_exit pid=[0-9]+ code=0\n`).MatchString(out) {
		t.Fatalf("a desktop that ended itself after a drained Quit was not reported as a clean exit: %v\n%s", err, out)
	}
	out, err, _ = run("quit-guardian-badframe", 10*time.Second)
	if err == nil || !regexp.MustCompile(`desktop_launcher_desktop_exit pid=[0-9]+ code=79\n`).MatchString(out) {
		t.Fatalf("an invalid line before the quit frame still yielded a clean exit: %v\n%s", err, out)
	}
	out, err, _ = run("quit-guardian-exit", 10*time.Second)
	if err != nil || strings.Contains(out, "quit_watchdog") {
		t.Fatalf("a desktop that exited on its own was killed: %v\n%s", err, out)
	}
	for _, role := range []string{"quit-guardian-silent", "quit-guardian-truncated", "quit-guardian-crlf"} {
		out, err, _ = run(role, 0)
		if err == nil || err.Error() != "timeout" || strings.Contains(out, "quit_watchdog") {
			t.Fatalf("%s: a desktop without an exact frame was killed: %v\n%s", role, err, out)
		}
	}
}

func TestReadExitFramesRefusesAtTheFirstInvalidLine(t *testing.T) {
	feed := func(lines ...string) <-chan []byte {
		c := make(chan []byte, len(lines))
		for _, l := range lines {
			c <- []byte(l)
		}
		close(c)
		return c
	}
	frame := string(quitFrame)
	cases := []struct {
		name              string
		lines             []string
		accepted, refused bool
	}{
		{"quit frame alone", []string{frame}, true, false},
		{"invalid line, then the quit frame", []string{"not-a-binding", frame}, false, true},
		{"quit frame, then an invalid line", []string{frame, "not-a-binding"}, true, true},
		{"carriage-return frame is not the frame", []string{frame + "\r"}, false, true},
		{"nothing", nil, false, false},
	}
	for _, c := range cases {
		accepted, refused := readExitFrames(feed(c.lines...), time.Second)
		if accepted != c.accepted || refused != c.refused {
			t.Fatalf("%s: accepted=%v refused=%v, want %v %v", c.name, accepted, refused, c.accepted, c.refused)
		}
	}
}
