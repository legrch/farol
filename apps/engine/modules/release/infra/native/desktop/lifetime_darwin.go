//go:build darwin

// Package desktop owns only the LaunchServices root's lifetime. The
// Electron child remains the updater predecessor and the single desktop owner.
package desktop

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"golang.org/x/sys/unix"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

var (
	errIdentityUnknown        = errors.New("desktop_launcher_identity_unknown")
	errObservationUnavailable = errors.New("desktop_launcher_observation_unavailable")
	errBindingInvalid         = errors.New("desktop_launcher_binding_invalid")
	errBindingNoncanonical    = errors.New("desktop_launcher_binding_noncanonical")
	errBindingRepeated        = errors.New("desktop_launcher_binding_repeated")
	errPredecessorChanged     = errors.New("desktop_launcher_predecessor_changed")
	errEngineChanged          = errors.New("desktop_launcher_engine_changed")
	errHelperChanged          = errors.New("desktop_launcher_helper_changed")
)

const frameLimit = 4096
const bindingLimit = 64

// quitFrame is the desktop's exact announcement, written after its drained
// Quit receipt and just before app.exit. Only these bytes are recognized.
var quitFrame = []byte(`{"schema":"farol.desktop-quit/1","drained":true}`)

// quitExitGrace bounds how long a drained desktop may stay alive inside its
// exit teardown. Electron 44 can hang there forever (2026-11-23,
// uv_thread_join); the drain already recorded that nothing is left to lose.
var quitExitGrace = 20 * time.Second

type identity struct {
	pid     int
	parent  int
	seconds int64
	micros  int32
}

func snapshot(pid int) (identity, error) {
	p, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || p == nil || int(p.Proc.P_pid) != pid {
		return identity{}, errIdentityUnknown
	}
	return identity{pid: pid, parent: int(p.Eproc.Ppid), seconds: p.Proc.P_starttime.Sec, micros: p.Proc.P_starttime.Usec}, nil
}

func (p identity) born() time.Time { return time.Unix(p.seconds, int64(p.micros)*1000) }

// started reports whether token names this process's start. The desktop's ps
// prints in the machine's zone, and Go loads Local once per process: after a
// zone change the two texts differ, so the instants are compared.
func (p identity) started(token string) bool { return updater.StartedAt(token, p.born()) }

// The kernel queue observes without reaping. Only the event-loop owner may
// signal or Wait the retained child: Go 1.26's Darwin Signal/Wait race otherwise
// permits a reused PID to receive the forwarded signal.
func arm(queue, pid int) error {
	change := unix.Kevent_t{Ident: uint64(pid), Filter: unix.EVFILT_PROC,
		Flags:  unix.EV_ADD | unix.EV_ONESHOT | unix.EV_RECEIPT,
		Fflags: unix.NOTE_EXIT | unix.NOTE_EXITSTATUS | unix.NOTE_EXIT_DETAIL}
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

// The frame records are the binding as the desktop writes it.
type frameBuild struct {
	BuildID string `json:"buildId"`
	Digest  string `json:"digest"`
	Version string `json:"version"`
}

type frameProcess struct {
	PID   int    `json:"pid"`
	Start string `json:"processStart"`
}

type frameBinding struct {
	Schema      string       `json:"schema"`
	OperationID string       `json:"operationId"`
	Action      string       `json:"action"`
	Location    string       `json:"installLocation"`
	Source      frameBuild   `json:"source"`
	Target      frameBuild   `json:"target"`
	Predecessor frameProcess `json:"predecessor"`
	Helper      frameProcess `json:"helper"`
	Deadline    int64        `json:"deadlineAt"`
}

func (f frameBinding) binding() client.DesktopLifetimeBinding {
	return client.DesktopLifetimeBinding{Schema: f.Schema, OperationID: f.OperationID, Action: f.Action, Location: f.Location,
		Source: client.DesktopLifetimeBuild(f.Source), Target: client.DesktopLifetimeBuild(f.Target),
		Predecessor: client.DesktopLifetimeProcess(f.Predecessor), Helper: client.DesktopLifetimeProcess(f.Helper), Deadline: f.Deadline}
}

func parse(line []byte, desktop int, now int64, validate func(client.DesktopLifetimeBinding, int, int64) bool) (client.DesktopLifetimeBinding, error) {
	var f frameBinding
	d := json.NewDecoder(bytes.NewReader(line))
	d.DisallowUnknownFields()
	if validate == nil || len(line) > frameLimit || d.Decode(&f) != nil || !validate(f.binding(), desktop, now) {
		return f.binding(), errBindingInvalid
	}
	// One canonical frame excludes duplicate keys, trailing values and silent
	// field normalization. The inherited channel is never renderer-controlled.
	canonical, err := json.Marshal(f)
	if err != nil || !bytes.Equal(line, canonical) {
		return f.binding(), errBindingNoncanonical
	}
	return f.binding(), nil
}

// lineage is one look at the three processes of a launch: the retained desktop,
// the engine that the desktop started and the helper that the engine started.
type lineage struct{ desktop, engine, helper identity }

func observe(desktop identity, b client.DesktopLifetimeBinding) (lineage, error) {
	current, err := snapshot(desktop.pid)
	if err != nil || current != desktop || !desktop.started(b.Predecessor.Start) {
		return lineage{}, errPredecessorChanged
	}
	helper, err := snapshot(b.Helper.PID)
	if err != nil || !helper.started(b.Helper.Start) {
		return lineage{}, errHelperChanged
	}
	// A helper whose engine ended belongs to launchd, which no desktop started.
	engine, err := snapshot(helper.parent)
	if err != nil || engine.pid == desktop.pid || engine.pid == os.Getpid() || engine.parent != desktop.pid {
		return lineage{}, errEngineChanged
	}
	return lineage{desktop: current, engine: engine, helper: helper}, nil
}

// enroll takes custody of the helper alone. The engine only proves whose helper
// it is: once enrolled, neither its end nor its successor changes anything.
func enroll(desktop identity, b client.DesktopLifetimeBinding, register func(pid int) error) error {
	before, err := observe(desktop, b)
	if err != nil {
		return err
	}
	if err := register(before.helper.pid); err != nil {
		return err
	}
	// Check the kernel microsecond starts as well as the legacy lstart tokens.
	// An exit/reuse during registration cannot acquire observation custody.
	after, err := observe(desktop, b)
	if err != nil {
		return err
	}
	if after != before || time.Now().UnixMilli() >= b.Deadline {
		return errHelperChanged
	}
	return nil
}

// Run starts the already packaged runtime. executable is captured before any
// update can replace canonical bundle paths. No path is executed after Quit.
func Run(executable string, args []string, input, output *os.File, diagnostics io.Writer, validate func(client.DesktopLifetimeBinding, int, int64) bool) int {
	diagnostics, releaseDiagnostics := nonFatalDiagnostics(diagnostics)
	defer releaseDiagnostics()
	if validate == nil {
		return 78
	}
	contents := filepath.Dir(filepath.Dir(filepath.Dir(executable)))
	if filepath.Base(executable) != "farol-backend" || !filepath.IsAbs(executable) || filepath.Base(filepath.Dir(executable)) != "app" || filepath.Base(filepath.Dir(filepath.Dir(executable))) != "Resources" || filepath.Base(contents) != "Contents" {
		_, _ = io.WriteString(diagnostics, "desktop_launcher_location_invalid\n")
		return 78
	}
	queue, err := unix.Kqueue()
	if err != nil {
		return 78
	}
	unix.CloseOnExec(queue)
	defer unix.Close(queue)
	metadata, childMetadata, err := os.Pipe()
	if err != nil {
		return 78
	}
	defer metadata.Close()
	defer childMetadata.Close()
	childACK, ack, err := os.Pipe()
	if err != nil {
		return 78
	}
	defer childACK.Close()
	defer ack.Close()
	runtime := filepath.Join(contents, "Frameworks", "Electron Runtime.app", "Contents", "MacOS", "Electron")
	command := exec.Command(runtime, append([]string{filepath.Join(contents, "Resources", "app")}, args...)...)
	command.Stdin, command.Stdout, command.Stderr = input, output, diagnostics
	command.Env = append(withoutLifetimeEnvironment(os.Environ()), "ELECTRON_FORCE_IS_PACKAGED=true", "FAROL_DESKTOP_LIFETIME=1")
	// Electron fd7/8 are this private metadata/ACK channel. Helper fd3/4 and
	// borrowed promotion lease/continue fd5/6 keep their existing meanings.
	// On the pinned Go Unix runtime, nil File.Fd() is the closed-slot sentinel;
	// the child fd map closes these reserved slots before exec, rather than
	// borrowing any parent descriptor. Native launch tests exercise this layout.
	command.ExtraFiles = []*os.File{nil, nil, nil, nil, childMetadata, childACK}
	if command.Start() != nil {
		return 78
	}
	childMetadata.Close()
	childACK.Close()
	desktop, err := snapshot(command.Process.Pid)
	if err != nil || desktop.parent != os.Getpid() || arm(queue, command.Process.Pid) != nil {
		// No updater request can have been accepted. Kill this retained, unreaped
		// child once, then reap synchronously; never look it up after Wait.
		_ = command.Process.Kill()
		_ = command.Wait()
		return 78
	}
	return hold(command, desktop, queue, metadata, ack, diagnostics, validate)
}

func withoutLifetimeEnvironment(env []string) []string {
	result := make([]string, 0, len(env))
	for _, v := range env {
		if !strings.HasPrefix(v, "FAROL_DESKTOP_LIFETIME=") && !strings.HasPrefix(v, "ELECTRON_FORCE_IS_PACKAGED=") {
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

func hold(command *exec.Cmd, desktop identity, queue int, metadata, ack *os.File, diagnostics io.Writer, validate func(client.DesktopLifetimeBinding, int, int64) bool) int {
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
		defer close(frames)
		s := bufio.NewScanner(metadata)
		s.Buffer(make([]byte, frameLimit+1), frameLimit+1)
		s.Split(exactLines)
		for s.Scan() {
			line := append([]byte(nil), s.Bytes()...)
			select {
			case frames <- line:
			case <-done:
				return
			}
		}
	}()
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(signals)
	seen := make(map[string]bool)
	helpers := make(map[int]string)
	exited, status := false, 0
	// The retained child is not reaped until its exit event, so its PID cannot
	// be reused: this owner alone may signal it, unlike an outside helper.
	var quitAt time.Time
	killed := false
	// announced: the desktop sent the exact drained-Quit frame. A desktop that
	// then ends itself by SIGKILL, to skip a teardown that can hang, finished
	// the same drained Quit as the watchdog's kill would have.
	announced := false
	for {
		select {
		case sig := <-signals:
			if exited {
				// An explicit termination of this root after desktop exit aborts
				// lifetime custody. It is not helper completion or OTA success.
				_, _ = io.WriteString(diagnostics, "desktop_launcher_terminated_with_helper\n")
				return 128 + int(sig.(syscall.Signal))
			}
			_ = command.Process.Signal(sig) // same owner, before the sole Wait
		case line, ok := <-frames:
			if !ok {
				frames = nil
				break
			}
			if bytes.Equal(line, quitFrame) {
				// No diagnostic write here: a blocked stderr must never delay
				// the watchdog on this sole event loop.
				if !exited && quitAt.IsZero() {
					quitAt = time.Now()
				}
				announced = true
				break
			}
			b, err := parse(line, desktop.pid, time.Now().UnixMilli(), validate)
			if err == nil && (exited || len(seen) >= bindingLimit || seen[b.OperationID] || helpers[b.Helper.PID] != "") {
				err = errBindingRepeated
			}
			if err == nil {
				err = enroll(desktop, b, func(pid int) error { return arm(queue, pid) })
			}
			if err != nil {
				_, _ = io.WriteString(diagnostics, "desktop_launcher_binding_refused\n")
				// Close admission, not lifetime: existing observed helpers remain.
				frames = nil
				metadata.Close()
				ack.Close()
				break
			}
			seen[b.OperationID] = true
			helpers[b.Helper.PID] = b.OperationID
			// Registration precedes ACK, which precedes the original fd3 request.
			// A lost ACK never releases the already observed original helper.
			_ = ack.SetWriteDeadline(time.UnixMilli(b.Deadline))
			if _, err := ack.Write(append(line, '\n')); err != nil {
				_, _ = io.WriteString(diagnostics, "desktop_launcher_ack_unknown\n")
				frames = nil
				metadata.Close()
				ack.Close()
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
			// Losing the observer must not release an already ACKed helper into
			// loginwindow cleanup. Close admission and retain this original root.
			// There is no replacement observer, PID absence guess or TTL. An
			// explicit root termination is an abort, never terminal evidence.
			frames = nil
			metadata.Close()
			ack.Close()
			return holdUncertain(command, exited, signals, diagnostics)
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
				if frames != nil && !announced {
					accepted, refused := readExitFrames(frames, 250*time.Millisecond)
					announced = accepted
					if refused {
						_, _ = io.WriteString(diagnostics, "desktop_launcher_binding_refused\n")
						frames = nil
						metadata.Close()
						ack.Close()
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
					// so the packaged teardown contract sees the same receipt.
					if (killed || announced) && killedByWatchdog(command) {
						status = 0
					}
				}
				if killed {
					_, _ = fmt.Fprintf(diagnostics, "desktop_launcher_quit_watchdog pid=%d\n", pid)
				}
				_, _ = fmt.Fprintf(diagnostics, "desktop_launcher_desktop_exit pid=%d code=%d\n", pid, status)
			} else if operation := helpers[pid]; operation != "" {
				_, _ = fmt.Fprintf(diagnostics, "desktop_launcher_helper_exit operation=%s pid=%d waitStatus=%d\n", operation, pid, event.Data)
				delete(helpers, pid)
			}
		}
		if !exited && !killed && !quitAt.IsZero() && time.Since(quitAt) >= quitExitGrace {
			// Same owner, before the sole Wait. No diagnostic write on this
			// path: a blocked stderr must not stall signalling or reaping.
			killed = command.Process.Kill() == nil
			quitAt = time.Time{}
		}
		if exited && len(helpers) == 0 {
			return status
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
	a := &asyncDiagnostics{lines: make(chan []byte, depth), done: make(chan struct{})}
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

// readExitFrames reads the frames already in flight when the desktop's exit is
// observed, bounded by limit. Like the live path, the first line that is not the
// exact drained-Quit frame closes admission: a quit frame after it is never
// honored. accepted is true only for the quit frame read before any such line.
func readExitFrames(frames <-chan []byte, limit time.Duration) (accepted, refused bool) {
	grace := time.After(limit)
	for {
		select {
		case line, ok := <-frames:
			if !ok {
				return accepted, refused
			}
			if !bytes.Equal(line, quitFrame) {
				return accepted, true
			}
			accepted = true
		case <-grace:
			return accepted, refused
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
