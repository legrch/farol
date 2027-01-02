//go:build darwin

// Package desktop owns only the LaunchServices root and its Electron child.
package desktop

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"golang.org/x/sys/unix"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

var (
	errIdentityUnknown        = errors.New("desktop_launcher_identity_unknown")
	errObservationUnavailable = errors.New("desktop_launcher_observation_unavailable")
)

const frameLimit = 256

// quitFrame is the desktop's exact announcement, written after its drained
// Quit receipt and just before app.exit. Only these bytes are recognized.
var quitFrame = []byte(`{"schema":"farol.desktop-quit/1","drained":true}`)

// unconfirmedQuitFrame is the desktop's exact announcement that it now calls
// Electron's exit after a Quit that was not both drained and recorded: what was
// left is not confirmed.
var unconfirmedQuitFrame = []byte(`{"schema":"farol.desktop-quit/1","drained":false}`)

// quitExitGrace bounds how long a desktop that sent either frame may stay alive
// inside its exit teardown. Electron 44 can hang there forever (2026-11-23,
// uv_thread_join). The kill is allowed because the desktop had already decided
// to end: after a drained Quit nothing is left to lose; otherwise the kill
// touches no run marker, and the next start checks what was left.
var quitExitGrace = 20 * time.Second

type identity struct {
	pid    int
	parent int
}

func snapshot(pid int) (identity, error) {
	p, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || p == nil || int(p.Proc.P_pid) != pid {
		return identity{}, errIdentityUnknown
	}
	return identity{
		pid:    pid,
		parent: int(p.Eproc.Ppid),
	}, nil
}

// The kernel queue observes without reaping. Only the event-loop owner may
// signal or Wait the retained child: Go 1.26's Darwin Signal/Wait race otherwise
// permits a reused PID to receive the forwarded signal.
func arm(queue, pid int) error {
	change := unix.Kevent_t{
		Ident:  uint64(pid),
		Filter: unix.EVFILT_PROC,
		Flags:  unix.EV_ADD | unix.EV_ONESHOT | unix.EV_RECEIPT,
		Fflags: unix.NOTE_EXIT | unix.NOTE_EXITSTATUS | unix.NOTE_EXIT_DETAIL,
	}
	var receipt [1]unix.Kevent_t
	n, err := unix.Kevent(queue, []unix.Kevent_t{change}, receipt[:], nil)
	for errors.Is(err, syscall.EINTR) { // a signal took the receipt; adding it again changes nothing
		n, err = unix.Kevent(queue, []unix.Kevent_t{change}, receipt[:], nil)
	}
	if err != nil || n != 1 || receipt[0].Ident != uint64(pid) || receipt[0].Filter != unix.EVFILT_PROC || receipt[0].Flags&unix.EV_ERROR == 0 || receipt[0].Data != 0 {
		return errObservationUnavailable
	}
	return nil
}

// New registers before AppKit starts. Keep both signals caught until process
// exit, even while the launcher decides whether to install after Wait.
func New() *connection {
	c := &connection{}
	signals := notify()
	c.Launch = func(executable string, args []string, input, output *os.File, diagnostics io.Writer, asked func()) update.Ended {
		return run(executable, args, input, output, diagnostics, signals, c, asked)
	}
	return c
}

func notify() chan os.Signal {
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT)
	return signals
}

// Run starts the already packaged runtime for the backend command.
func Run(executable string, args []string, input, output *os.File, diagnostics io.Writer, asked func()) update.Ended {
	return run(executable, args, input, output, diagnostics, nil, &connection{}, asked)
}

func run(executable string, args []string, input, output *os.File, diagnostics io.Writer, signals <-chan os.Signal, c *connection, asked func()) update.Ended {
	diagnostics, releaseDiagnostics := nonFatalDiagnostics(diagnostics)
	defer releaseDiagnostics()
	contents := filepath.Dir(filepath.Dir(filepath.Dir(executable)))
	if filepath.Base(executable) != "farol-backend" || !filepath.IsAbs(executable) || filepath.Base(filepath.Dir(executable)) != "app" || filepath.Base(filepath.Dir(filepath.Dir(executable))) != "Resources" || filepath.Base(contents) != "Contents" {
		_, _ = io.WriteString(diagnostics, "desktop_launcher_location_invalid\n")
		return update.Ended{Code: 78}
	}
	queue, err := unix.Kqueue()
	if err != nil {
		return update.Ended{Code: 78}
	}
	unix.CloseOnExec(queue)
	defer unix.Close(queue)
	metadata, childMetadata, err := os.Pipe()
	if err != nil {
		return update.Ended{Code: 78}
	}
	defer metadata.Close()
	defer childMetadata.Close()
	// os.Pipe creates close-on-exec descriptors. Only the launcher keeps the
	// status writer, so even SIGKILL delivers EOF to the desktop.
	childLifeline, lifeline, err := os.Pipe()
	if err != nil {
		return update.Ended{Code: 78}
	}
	defer lifeline.Close()
	defer childLifeline.Close()
	runtime := filepath.Join(contents, "Frameworks", "Electron Runtime.app", "Contents", "MacOS", "Electron")
	command := exec.Command(runtime, append([]string{filepath.Join(contents, "Resources", "app")}, args...)...)
	command.Stdin, command.Stdout, command.Stderr = input, output, diagnostics
	command.Env = append(withoutLifetimeEnvironment(os.Environ()), "ELECTRON_FORCE_IS_PACKAGED=true", "FAROL_DESKTOP_LIFETIME=1", "FAROL_DESKTOP_LIFELINE=1")
	// On the pinned Go Unix runtime, nil File.Fd() is the closed-slot sentinel;
	// the child fd map closes these reserved slots before exec, rather than
	// borrowing any parent descriptor. Native launch tests exercise this layout.
	command.ExtraFiles = []*os.File{nil, nil, nil, nil, childMetadata, childLifeline}
	if signals == nil {
		temporary := notify()
		defer signal.Stop(temporary)
		signals = temporary
	}
	if command.Start() != nil {
		return update.Ended{Code: 78}
	}
	childMetadata.Close()
	childLifeline.Close()
	desktop, err := snapshot(command.Process.Pid)
	if err != nil || desktop.parent != os.Getpid() || arm(queue, command.Process.Pid) != nil {
		_ = command.Process.Kill()
		_ = command.Wait()
		return update.Ended{Code: 78}
	}
	detach := c.attach(lifeline)
	defer detach()
	return hold(command, desktop, queue, metadata, signals, diagnostics, asked)
}

// One non-blocking write below PIPE_BUF either sends the whole line or drops
// it. os.File.Write would wait for the pipe to become writable again.
func (c *connection) attach(pipe *os.File) func() {
	fd := int(pipe.Fd())
	if fd < 3 || unix.SetNonblock(fd, true) != nil {
		return func() {}
	}
	return c.connect(func(line []byte) {
		_, _ = unix.Write(fd, line)
	})
}

func withoutLifetimeEnvironment(env []string) []string {
	result := make([]string, 0, len(env))
	for _, v := range env {
		if !strings.HasPrefix(v, "FAROL_DESKTOP_LIFETIME=") &&
			!strings.HasPrefix(v, "FAROL_DESKTOP_LIFELINE=") &&
			!strings.HasPrefix(v, "ELECTRON_FORCE_IS_PACKAGED=") {
			result = append(result, v)
		}
	}
	return result
}

// Go deliberately raises SIGPIPE for EPIPE on fd1/2. An owned duplicate above
// those slots keeps a vanished diagnostic reader from terminating custody.
// Failure to attach diagnostics discards logs, never lifetime ownership.
func nonFatalDiagnostics(writer io.Writer) (io.Writer, func()) {
	if writer == nil {
		return io.Discard, func() {}
	}
	file, ok := writer.(*os.File)
	if !ok || file.Fd() > 2 {
		return writer, func() {}
	}
	fd, err := unix.FcntlInt(file.Fd(), unix.F_DUPFD_CLOEXEC, 3)
	if err != nil {
		return io.Discard, func() {}
	}
	owned := os.NewFile(uintptr(fd), "desktop-launcher-diagnostics")
	return owned, func() { _ = owned.Close() }
}

func hold(command *exec.Cmd, desktop identity, queue int, metadata *os.File, signals <-chan os.Signal, diagnostics io.Writer, asked func()) update.Ended {
	diagnostics, releaseDiagnostics := nonFatalDiagnostics(diagnostics)
	defer releaseDiagnostics()
	// The lifetime loop never blocks on stderr: a full pipe with a live but
	// stalled reader must not delay signalling, reaping or return.
	async := newAsyncDiagnostics(diagnostics, 64)
	defer async.close(time.Second)
	diagnostics = async
	frames := make(chan []byte)
	done := make(chan struct{})
	readerDone := make(chan struct{})
	defer func() { metadata.Close(); close(done); <-readerDone }()
	go func() {
		defer close(readerDone)
		readFrames(metadata, frames, done)
	}()
	exited, status := false, 0
	// The retained child is not reaped until its exit event, so its PID cannot
	// be reused: this owner alone may signal it, until Wait.
	var quitAt time.Time
	killed := false
	// A desktop that sends a drained Quit and ends itself by SIGKILL has
	// finished the same Quit as the watchdog's kill would have. An unconfirmed
	// frame arms the same watchdog without confirming the drain.
	receipt := announcement{asked: asked}
	for {
		select {
		case sig := <-signals:
			_ = command.Process.Signal(sig) // same owner, before the sole Wait
		case line, ok := <-frames:
			if !ok {
				frames = nil
				break
			}
			if !receipt.accept(line) {
				frames = nil
				metadata.Close()
				break
			}
			if !bytes.Equal(line, checkFrame) && !exited && quitAt.IsZero() {
				quitAt = time.Now()
			}
		default:
		}
		var events [8]unix.Kevent_t
		// Bounded kernel wait serves signals and new frames; it does not decide
		// lifetime by elapsed time. Only original process exit events do that.
		timeout := unix.NsecToTimespec(int64(25 * time.Millisecond))
		n, err := unix.Kevent(queue, nil, events[:], &timeout)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if err != nil {
			metadata.Close()
			return update.Ended{Code: holdUncertain(command, exited, signals, diagnostics)}
		}
		for _, event := range events[:n] {
			if event.Filter != unix.EVFILT_PROC || event.Fflags&unix.NOTE_EXIT == 0 || event.Flags&unix.EV_ERROR != 0 {
				continue
			}
			pid := int(event.Ident)
			if pid == desktop.pid && !exited {
				exited = true // disable all signal forwarding BEFORE reaping
				// A frame written just before the desktop ended itself may still be
				// in flight to this loop. Read what is already there, bounded, so a
				// drained Quit is not mistaken for a crash.
				if frames != nil && !receipt.drained {
					refused := receipt.readExitFrames(frames, 250*time.Millisecond)
					if refused {
						_, _ = io.WriteString(diagnostics, "desktop_launcher_frame_refused\n")
						frames = nil
						metadata.Close()
					}
				}
				err := command.Wait()
				if err != nil {
					status = 79
					if command.ProcessState != nil && command.ProcessState.ExitCode() >= 0 {
						status = command.ProcessState.ExitCode()
					}
					// An accepted drained Quit ended by SIGKILL (the watchdog's, or the
					// desktop's own hard exit) is a clean desktop exit: report code 0
					// so the packaged teardown contract sees the same receipt. A kill
					// after the unconfirmed frame alone is not clean.
					if receipt.drained && killedByWatchdog(command) {
						status = 0
					}
				}
				if killed {
					_, _ = fmt.Fprintf(diagnostics, "desktop_launcher_quit_watchdog pid=%d\n", pid)
				}
				_, _ = fmt.Fprintf(diagnostics, "desktop_launcher_desktop_exit pid=%d code=%d\n", pid, status)
			}
		}
		if !exited && !killed && !quitAt.IsZero() && time.Since(quitAt) >= quitExitGrace {
			// Same owner, before the sole Wait. No diagnostic write on this
			// path: a blocked stderr must not stall signalling or reaping.
			killed = command.Process.Kill() == nil
			quitAt = time.Time{}
		}
		if exited {
			return update.Ended{
				Code:    status,
				Drained: receipt.drained,
				Restart: receipt.restart,
			}
		}
	}
}

// asyncDiagnostics hands lines to one writer goroutine through a bounded
// queue and drops them when it is full. close waits a bounded time to flush.
type asyncDiagnostics struct {
	lines chan []byte
	done  chan struct{}
}

func newAsyncDiagnostics(w io.Writer, depth int) *asyncDiagnostics {
	a := &asyncDiagnostics{
		lines: make(chan []byte, depth),
		done:  make(chan struct{}),
	}
	go func() {
		defer close(a.done)
		for line := range a.lines {
			_, _ = w.Write(line)
		}
	}()
	return a
}

func (a *asyncDiagnostics) Write(p []byte) (int, error) {
	select {
	case a.lines <- append([]byte(nil), p...):
	default:
	}
	return len(p), nil
}

func (a *asyncDiagnostics) close(limit time.Duration) {
	close(a.lines)
	select {
	case <-a.done:
	case <-time.After(limit):
	}
}

// readFrames hands over complete lines. An oversized line ends admission, and the
// closed pipe makes the desktop's next write fail, so it does not count on the
// watchdog.
func readFrames(metadata io.ReadCloser, frames chan<- []byte, done <-chan struct{}) {
	defer close(frames)
	s := bufio.NewScanner(metadata)
	s.Buffer(make([]byte, frameLimit), frameLimit)
	s.Split(exactLines)
	for s.Scan() {
		line := append([]byte(nil), s.Bytes()...)
		select {
		case frames <- line:
		case <-done:
			return
		}
	}
	if s.Err() != nil {
		metadata.Close()
	}
}

// exactLines yields only complete newline-terminated lines, byte for byte: no
// carriage-return stripping and no unterminated final token at EOF, so a
// truncated or noncanonical frame never matches.
func exactLines(data []byte, atEOF bool) (int, []byte, error) {
	if i := bytes.IndexByte(data, '\n'); i >= 0 {
		return i + 1, data[:i], nil
	}
	if atEOF {
		return len(data), nil, nil
	}
	return 0, nil, nil
}

var checkFrame = []byte(`{"schema":"farol.desktop-update/1","order":"check"}`)
var restartFrame = []byte(`{"schema":"farol.desktop-quit/1","drained":true,"restart":true}`)

type announcement struct {
	asked   func()
	drained bool
	restart bool
}

// Both paths stop at the first unrecognized line. An order never arms the
// watchdog. Only the first drained announcement decides about restarting.
func (a *announcement) accept(line []byte) bool {
	switch {
	case bytes.Equal(line, checkFrame):
		a.asked()
	case bytes.Equal(line, unconfirmedQuitFrame):
	case bytes.Equal(line, quitFrame), bytes.Equal(line, restartFrame):
		if !a.drained {
			a.drained = true
			a.restart = bytes.Equal(line, restartFrame)
		}
	default:
		return false
	}
	return true
}

func (a *announcement) readExitFrames(frames <-chan []byte, limit time.Duration) bool {
	grace := time.After(limit)
	for {
		select {
		case line, ok := <-frames:
			if !ok {
				return false
			}
			if !a.accept(line) {
				return true
			}
		case <-grace:
			return false
		}
	}
}

// killedByWatchdog reports whether the reaped child ended by SIGKILL, so an
// independent failure in the same instant keeps its own status.
func killedByWatchdog(command *exec.Cmd) bool {
	ws, ok := command.ProcessState.Sys().(syscall.WaitStatus)
	return ok && ws.Signaled() && ws.Signal() == syscall.SIGKILL
}

func holdUncertain(command *exec.Cmd, reaped bool, signals <-chan os.Signal, diagnostics io.Writer) int {
	_, _ = io.WriteString(diagnostics, "desktop_launcher_observation_unknown lifetime_held_until_explicit_termination\n")
	sig := <-signals
	if !reaped {
		// The retained child has not been reaped, so its PID cannot have been
		// reused. This explicit abort is the only remaining signaling owner.
		_ = command.Process.Signal(sig)
	}
	return 128 + int(sig.(syscall.Signal))
}
