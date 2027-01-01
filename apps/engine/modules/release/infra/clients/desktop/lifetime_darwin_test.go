//go:build darwin

package desktop

import (
	"bufio"
	"bytes"
	"errors"
	"golang.org/x/sys/unix"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/domain/update"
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
// process events. They have no LaunchServices, profile or GUI claim.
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
	if role == "native" {
		launch := New().Launch
		if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
		backend := filepath.Join(root, "Contents", "Resources", "app", "farol-backend")
		ended := launch(backend, nil, os.Stdin, os.Stdout, os.Stderr, func() {})
		if ended.Code != 79 {
			t.Fatalf("queued termination was not forwarded: %+v", ended)
		}
		if err := syscall.Kill(os.Getpid(), syscall.SIGINT); err != nil {
			t.Fatal(err)
		}
		time.Sleep(100 * time.Millisecond)
		os.Exit(ended.Code)
	}
	if role == "lifeline" {
		if os.Getenv("FAROL_DESKTOP_LIFETIME") != "1" {
			backend := filepath.Join(root, "Contents", "Resources", "app", "farol-backend")
			os.Exit(Run(backend, []string{executable}, os.Stdin, os.Stdout, os.Stderr, func() {}).Code)
		}
		if os.Getenv("FAROL_DESKTOP_LIFELINE") != "1" {
			t.Fatal("launcher did not advertise its lifeline")
		}
		// The desktop reports what it sees to the test through stdout.
		// A Quit frame must leave the lifeline open until the launcher dies.
		poll := []unix.PollFd{{Fd: 8, Events: unix.POLLIN}}
		// A runtime signal can interrupt poll even while the parent is
		// exiting. Keep the original deadline and require the actual EOF.
		observe := func(phase string, limit time.Duration, want int) {
			t.Helper()
			deadline := time.Now().Add(limit)
			for {
				remaining := max(0, time.Until(deadline))
				ms := int((remaining + time.Millisecond - 1) / time.Millisecond)
				n, err := unix.Poll(poll, ms)
				if errors.Is(err, syscall.EINTR) && (limit == 0 || time.Now().Before(deadline)) {
					continue
				}
				if err != nil || n != want {
					t.Fatalf("%s: lifeline %v, events %d, want %d: %v", phase, poll, n, want, err)
				}
				return
			}
		}
		observe("at start", 0, 0)
		if _, err := os.NewFile(7, "metadata").Write(append(quitFrame, '\n')); err != nil {
			t.Fatal(err)
		}
		observe("after Quit frame", 100*time.Millisecond, 0)
		_, _ = os.Stdout.WriteString("ready\n")
		observe("waiting for launcher death", 5*time.Second, 1)
		if n, err := os.NewFile(8, "lifeline").Read(make([]byte, 1)); n != 0 || err != io.EOF {
			t.Fatalf("lifeline read: %d %v", n, err)
		}
		_, _ = os.Stdout.WriteString("eof\n")
		os.Exit(0)
	}
	if role == "diagnostics" {
		diagnostics, release := nonFatalDiagnostics(os.Stderr)
		_, _ = io.WriteString(diagnostics, "closed diagnostic observer\n")
		release()
		os.Exit(0)
	}
	if strings.HasPrefix(role, "quit-desktop-") {
		// A desktop that announces (or not) a Quit, then either hangs
		// ignoring SIGTERM like a stuck exit teardown, or exits on its own.
		signal.Ignore(syscall.SIGTERM)
		metadata := os.NewFile(7, "metadata")
		switch role {
		case "quit-desktop-silent":
		case "quit-desktop-restart-exit":
			both := append(append([]byte(nil), checkFrame...), '\n')
			if _, err := metadata.Write(append(append(both, restartFrame...), '\n')); err != nil {
				os.Exit(85)
			}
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
		case "quit-desktop-unconfirmed-hang", "quit-desktop-unconfirmed-exit":
			if _, err := metadata.Write(append(unconfirmedQuitFrame, '\n')); err != nil {
				os.Exit(85)
			}
		case "quit-desktop-upgraded-hang":
			both := append(append([]byte(nil), unconfirmedQuitFrame...), '\n')
			if _, err := metadata.Write(append(append(both, quitFrame...), '\n')); err != nil {
				os.Exit(85)
			}
		default:
			if _, err := metadata.Write(append(quitFrame, '\n')); err != nil {
				os.Exit(85)
			}
		}
		// Witness for the test clock: written after the frame (or its absence).
		_ = os.WriteFile(filepath.Join(root, "announced"), nil, 0600)
		if strings.HasSuffix(role, "-hang") {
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
		if strings.HasSuffix(role, "-exit") {
			time.Sleep(50 * time.Millisecond)
			os.Exit(0)
		}
		// Silent: a stuck child that never announced a drained Quit. Elapsed
		// time alone must not kill it; the test ends it via the group.
		time.Sleep(time.Hour)
	}
	if strings.HasPrefix(role, "quit-guardian-") {
		quitExitGrace = time.Second
		if strings.HasSuffix(role, "-exit") {
			// Ample margin: a race-instrumented child exits slowly.
			quitExitGrace = 3 * time.Second
		}
		q, err := unix.Kqueue()
		if err != nil {
			os.Exit(80)
		}
		defer unix.Close(q)
		r, w, _ := os.Pipe()
		c := actor("quit-desktop-" + strings.TrimPrefix(role, "quit-guardian-"))
		c.ExtraFiles = []*os.File{nil, nil, nil, nil, w}
		if c.Start() != nil {
			os.Exit(81)
		}
		w.Close()
		desktop, err := snapshot(c.Process.Pid)
		if err != nil || arm(q, c.Process.Pid) != nil {
			c.Process.Kill()
			c.Wait()
			os.Exit(82)
		}
		orders := 0
		ended := hold(c, desktop, q, r, make(chan os.Signal), os.Stderr, func() { orders++ })
		restarting := role == "quit-guardian-restart-exit"
		if ended.Restart != restarting || (orders == 1) != restarting {
			t.Fatalf("role %s, restart %v, orders %d", role, ended.Restart, orders)
		}
		wantDrained := !strings.Contains(role, "unconfirmed") && role != "quit-guardian-badframe"
		if ended.Drained != wantDrained {
			t.Fatalf("role %s, drained %v", role, ended.Drained)
		}
		os.Exit(ended.Code)
	}
	os.Exit(83)
}

func TestLifetimeStripsInheritedLifeline(t *testing.T) {
	env := withoutLifetimeEnvironment([]string{"FAROL_DESKTOP_LIFELINE=1", "KEEP=1", "FAROL_DESKTOP_LIFELINE=stale"})
	if len(env) != 1 || env[0] != "KEEP=1" {
		t.Fatal("inherited lifeline was not stripped")
	}
}

func TestLifetimeNativeSignalsBeforeStartAndAfterWait(t *testing.T) {
	root := t.TempDir()
	runtime := filepath.Join(root, "Contents", "Frameworks", "Electron Runtime.app", "Contents", "MacOS", "Electron")
	if err := os.MkdirAll(filepath.Dir(runtime), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(runtime, []byte("#!/bin/sh\nexec /bin/sleep 3\n"), 0700); err != nil {
		t.Fatal(err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.CommandContext(t.Context(), executable, "-test.run=^TestLifetimeActor$")
	child.Env = append(withoutActorEnvironment(os.Environ()), "FAROL_LIFETIME_TEST_ACTOR=native", "FAROL_LIFETIME_TEST_ROOT="+root)
	output, err := child.CombinedOutput()
	if err == nil || child.ProcessState.ExitCode() != 79 {
		t.Fatalf("launcher lost the desktop code: %v %s", err, output)
	}
}

func TestLifetimeLauncherDeathClosesLifeline(t *testing.T) {
	root := t.TempDir()
	runtime := filepath.Join(root, "Contents", "Frameworks", "Electron Runtime.app", "Contents", "MacOS", "Electron")
	if err := os.MkdirAll(filepath.Dir(runtime), 0700); err != nil {
		t.Fatal(err)
	}
	// Run puts the app directory first. The next argument is this test binary.
	if err := os.WriteFile(runtime, []byte("#!/bin/sh\nexec \"$2\" -test.run=^TestLifetimeActor$\n"), 0700); err != nil {
		t.Fatal(err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c := exec.Command(executable, "-test.run=^TestLifetimeActor$")
	c.Env = append(withoutLifetimeEnvironment(withoutActorEnvironment(os.Environ())), "FAROL_LIFETIME_TEST_ACTOR=lifeline", "FAROL_LIFETIME_TEST_ROOT="+root)
	c.Stderr = os.Stderr
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	c.Stdout = writer
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	defer c.Wait()
	defer c.Process.Kill()
	writer.Close()
	if err := reader.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	lines := bufio.NewReader(reader)
	expect := func(want string) {
		t.Helper()
		got, err := lines.ReadString('\n')
		if err != nil || got != want {
			rest, _ := io.ReadAll(lines)
			t.Fatalf("desktop said %q, want %q: %v", got+string(rest), want, err)
		}
	}
	expect("ready\n")
	if err := c.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	expect("eof\n")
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
	// The unconfirmed frame arms the same watchdog, but its kill is not clean.
	for _, c := range []struct {
		role, code string
		watchdog   bool
	}{
		{"quit-guardian-unconfirmed-hang", "79", true},
		{"quit-guardian-unconfirmed-exit", "0", false},
		{"quit-guardian-restart-exit", "0", false},
		{"quit-guardian-upgraded-hang", "0", true},
	} {
		out, err, _ = run(c.role, 10*time.Second)
		exit := regexp.MustCompile(`desktop_launcher_desktop_exit pid=[0-9]+ code=` + c.code + `\n`)
		// The guardian ends with the status it reports.
		if (err == nil) != (c.code == "0") || (err != nil && err.Error() == "timeout") ||
			strings.Contains(out, "quit_watchdog") != c.watchdog || strings.Contains(out, "frame_refused") || !exit.MatchString(out) {
			t.Fatalf("%s: %v\n%s", c.role, err, out)
		}
		if c.watchdog {
			if _, err := os.Stat(filepath.Join(lastRoot, "alive")); err != nil {
				t.Fatalf("%s: killed before most of the grace had passed: %v\n%s", c.role, err, out)
			}
		}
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
		{"unconfirmed frame alone", []string{string(unconfirmedQuitFrame)}, false, false},
		{"unconfirmed frame, then the quit frame", []string{string(unconfirmedQuitFrame), frame}, true, false},
		{"nothing", nil, false, false},
	}
	for _, c := range cases {
		a := announcement{}
		refused := a.readExitFrames(feed(c.lines...), time.Second)
		accepted := a.drained
		if accepted != c.accepted || refused != c.refused {
			t.Fatalf("%s: accepted=%v refused=%v, want %v %v", c.name, accepted, refused, c.accepted, c.refused)
		}
	}
}

func TestReadFramesClosesThePipeAfterAnOversizedLine(t *testing.T) {
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	defer write.Close()
	frames := make(chan []byte, 2)
	go readFrames(read, frames, nil)
	sent := append(append(bytes.Clone(checkFrame), '\n'), bytes.Repeat([]byte("x"), frameLimit+1)...)
	if _, err := write.Write(sent); err != nil {
		t.Fatal(err)
	}
	var got [][]byte
	for line := range frames {
		got = append(got, line)
	}
	if len(got) != 1 || !bytes.Equal(got[0], checkFrame) {
		t.Fatalf("frames %q", got)
	}
	// The reader closes the pipe before it reports the end of the frames.
	if _, err := write.Write(append(bytes.Clone(quitFrame), '\n')); !errors.Is(err, syscall.EPIPE) {
		t.Fatalf("a Quit frame was accepted after the end: %v", err)
	}
}

func TestUpdateFramesAtExit(t *testing.T) {
	const order = `{"schema":"farol.desktop-update/1","order":"check"}`
	const restart = `{"schema":"farol.desktop-quit/1","drained":true,"restart":true}`
	for _, tc := range []struct {
		lines                      []string
		asked                      int
		accepted, restart, refused bool
	}{
		{[]string{order, order, restart}, 2, true, true, false},
		{[]string{order, string(quitFrame)}, 1, true, false, false},
		{[]string{order}, 1, false, false, false},
		{[]string{order, "unknown", restart}, 1, false, false, true},
		{[]string{restart + "\r"}, 0, false, false, true},
		{[]string{string(unconfirmedQuitFrame), restart}, 0, true, true, false},
	} {
		frames := make(chan []byte, len(tc.lines))
		for _, line := range tc.lines {
			frames <- []byte(line)
		}
		close(frames)
		asked := 0
		a := announcement{asked: func() { asked++ }}
		refused := a.readExitFrames(frames, time.Second)
		if refused != tc.refused || a.drained != tc.accepted || a.restart != tc.restart || asked != tc.asked {
			t.Fatalf("lines %q, refused %v, drained %v, restart %v, orders %d", tc.lines, refused, a.drained, a.restart, asked)
		}
	}
}

func TestStalledAndClosedLifeline(t *testing.T) {
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	defer write.Close()
	c := &connection{}
	detach := c.attach(write)
	defer detach()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 10000 {
			c.Tell(update.Status{State: update.Checking})
		}
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		read.Close()
		<-done
		t.Fatal("a stalled lifeline blocked Tell")
	}
	read.Close()
	c.Tell(update.Status{State: update.Current})
}
