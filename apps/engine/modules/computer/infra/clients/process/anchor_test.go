//go:build unix

package process

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// These tests run the real watchdog, this test binary in its mode, over real
// commands that are not confined. Only a refused signal, a long grace and another
// time of day are made up, because nothing on a machine produces them to order.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == WatchdogCommand {
		if len(os.Args) == 2 {
			os.Exit(Watchdog(nil))
		}
		os.Exit(brokenWatchdog(os.Args[2], os.Args[3]))
	}
	if len(os.Args) == 5 && os.Args[1] == "watchdog-engine" {
		os.Exit(anchorEngine(os.Args[2], os.Args[3], os.Args[4]))
	}
	if len(os.Args) > 1 && platformModes[os.Args[1]] != nil {
		os.Exit(platformModes[os.Args[1]](os.Args[2:]))
	}
	os.Exit(m.Run())
}

// platformModes are what this test binary also is on one platform only.
var platformModes = map[string]func([]string) int{}

const (
	refuseRoot = "refuse-root"
	refuseTerm = "refuse-term"
	refuseKill = "refuse-kill"
	killItself = "kill-itself"
	longGrace  = "long-grace"
	noFault    = "no-fault"
)

// brokenWatchdog writes each signal that it attempts into the journal and
// refuses the named one, or lets its KILL miss everybody but itself. Its clock on the wall is off by what setClock wrote.
func brokenWatchdog(fault, journal string) int {
	attempt := func(name string, refused bool, send func() error) error {
		file, err := os.OpenFile(journal, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0600)
		if err != nil {
			return err
		}
		_, err = file.WriteString(name + "\n")
		if closeErr := file.Close(); err != nil || closeErr != nil {
			return errors.Join(err, closeErr)
		}
		if refused {
			return syscall.EPERM
		}
		return send()
	}
	effects := watchdogEffects{
		grace: 500 * time.Millisecond,
		wall: func() time.Time {
			raw, _ := os.ReadFile(journal + ".clock")
			change, _ := time.ParseDuration(string(raw))
			return time.Now().Round(0).Add(change)
		},
	}
	if fault == longGrace {
		effects.grace = time.Hour
	}
	effects.root = func(root *os.Process) error { return attempt("root", fault == refuseRoot, root.Kill) }
	effects.group = func(signal syscall.Signal) error {
		name, refused := "TERM", fault == refuseTerm
		if signal == syscall.SIGKILL {
			name, refused = "KILL", fault == refuseKill
		}
		target := -os.Getpid()
		if signal == syscall.SIGKILL && fault == killItself {
			target = os.Getpid()
		}
		return attempt(name, refused, func() error { return syscall.Kill(target, signal) })
	}
	return runWatchdog(nil, effects)
}

const anchorPatience = 30 * time.Second

var anchorID = strings.Repeat("a", 64)

// anchorHelper is one started watchdog and the engine's end of its channel.
type anchorHelper struct {
	command *exec.Cmd
	channel *net.UnixConn
	reader  *bufio.Reader
	waited  bool
}

func startAnchorHelper(directory string, extra []*os.File, arguments ...string) (*anchorHelper, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	// A process that another goroutine starts must not inherit the engine's end.
	syscall.ForkLock.RLock()
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err == nil {
		unix.CloseOnExec(pair[0])
		unix.CloseOnExec(pair[1])
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		return nil, err
	}
	ours, theirs := os.NewFile(uintptr(pair[0]), "ours"), os.NewFile(uintptr(pair[1]), "theirs")
	defer ours.Close()
	defer theirs.Close()
	connection, err := net.FileConn(ours)
	if err != nil {
		return nil, err
	}
	command := exec.Command(self, append([]string{WatchdogCommand}, arguments...)...)
	command.Dir, command.Env = directory, []string{"FOREIGN=engine"}
	command.ExtraFiles = append([]*os.File{theirs}, extra...)
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := command.Start(); err != nil {
		connection.Close()
		return nil, err
	}
	return &anchorHelper{
		command: command,
		channel: connection.(*net.UnixConn),
		reader:  bufio.NewReaderSize(connection, watchdogFrameLimit),
	}, nil
}

func (h *anchorHelper) send(message any) error {
	raw, err := json.Marshal(message)
	if err != nil {
		return err
	}
	_, err = h.channel.Write(append(raw, '\n'))
	return err
}

func (h *anchorHelper) order(kind string) error {
	return h.send(watchdogControl{
		Type: kind,
		ID:   anchorID,
	})
}

// next is the next message, io.EOF at a clean end of the channel.
func (h *anchorHelper) next() (map[string]any, error) {
	if err := h.channel.SetReadDeadline(time.Now().Add(anchorPatience)); err != nil {
		return nil, err
	}
	raw, err := h.reader.ReadSlice('\n')
	if err != nil {
		if errors.Is(err, syscall.ECONNRESET) && len(raw) == 0 {
			err = io.EOF // The watchdog ended with an unread message of ours.
		}
		return nil, err
	}
	var message map[string]any
	if err := json.Unmarshal(raw, &message); err != nil {
		return nil, err
	}
	return message, nil
}

func (h *anchorHelper) until(kind string) error {
	for {
		message, err := h.next()
		if err != nil {
			return fmt.Errorf("before %s: %w", kind, err)
		}
		if message["type"] == kind {
			return nil
		}
	}
}

type anchorRun struct {
	*testing.T
	*anchorHelper
	directory string
	journal   string
	stdout    []byte
	stderr    []byte
	kinds     []string // All but the output, in their order.
	last      map[string]map[string]any
}

func newAnchorRun(t *testing.T, fault string, extra ...*os.File) *anchorRun {
	t.Helper()
	directory, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	r := &anchorRun{
		T:         t,
		directory: directory,
		journal:   filepath.Join(directory, "signals"),
		last:      map[string]map[string]any{},
	}
	var arguments []string
	if fault != "" {
		arguments = []string{fault, r.journal}
	}
	r.anchorHelper, err = startAnchorHelper(directory, extra, arguments...)
	must(t, err)
	t.Cleanup(func() {
		// The group number is this test's only until it has waited for its leader.
		if !r.waited {
			_ = syscall.Kill(-r.command.Process.Pid, syscall.SIGKILL)
			_ = r.command.Wait()
		}
		r.channel.Close()
	})
	return r
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func anchorPrepare(directory string, lifetime time.Duration, stdin []byte, executable string, arguments ...string) watchdogPrepare {
	return watchdogPrepare{
		Type:        "prepare",
		ID:          anchorID,
		Executable:  executable,
		Args:        append([]string{}, arguments...),
		Cwd:         directory,
		Environment: map[string]string{"PATH": "/usr/bin:/bin"},
		Stdin:       base64.StdEncoding.EncodeToString(stdin),
		Deadline:    time.Now().Add(lifetime).UnixMilli(),
	}
}

// launch brings one command up to its ready message.
func (r *anchorRun) launch(prepare watchdogPrepare) {
	r.Helper()
	must(r.T, r.send(prepare))
	r.expect("prepared")
	must(r.T, r.order("start"))
	r.expect("ready")
}

func (r *anchorRun) shell(script string, arguments ...string) {
	r.Helper()
	r.launch(anchorPrepare(r.directory, 5*time.Minute, nil, "/bin/sh", append([]string{"-c", script, "sh"}, arguments...)...))
}

func (r *anchorRun) expect(kind string) {
	r.Helper()
	message, err := r.next()
	if err != nil || message["type"] != kind || message["id"] != anchorID {
		r.Fatalf("not %s: %v %v", kind, message, err)
	}
}

// take keeps one message and tells whether the channel is still open.
func (r *anchorRun) take() bool {
	r.Helper()
	message, err := r.next()
	if err == io.EOF {
		return false
	}
	if err != nil {
		r.Fatal(err)
	}
	kind, _ := message["type"].(string)
	if text, ok := message["data"].(string); ok {
		data, err := base64.StdEncoding.DecodeString(text)
		if err != nil || len(data) == 0 || len(data) > watchdogChunkLimit {
			r.Fatalf("output message of %d bytes: %v", len(data), err)
		}
		if kind == "stdout" {
			r.stdout = append(r.stdout, data...)
		} else {
			r.stderr = append(r.stderr, data...)
		}
		return true
	}
	r.kinds, r.last[kind] = append(r.kinds, kind), message
	return true
}

func (r *anchorRun) drain() {
	r.Helper()
	for r.take() {
	}
}

func (r *anchorRun) printed(text string) {
	r.Helper()
	for !strings.Contains(string(r.stdout), text) {
		if !r.take() {
			r.Fatalf("no %q in %q", text, r.stdout)
		}
	}
}

func (r *anchorRun) told(kinds ...string) {
	r.Helper()
	if !slices.Equal(r.kinds, kinds) {
		r.Fatalf("messages %v, not %v", r.kinds, kinds)
	}
}

// ended waits for the watchdog as the engine does. A killed one took its whole
// group along: on Linux with its own KILL, on macOS the engine ends a member that
// was just being forked. What a failure leaves is ended while its leader, not yet
// reaped, still holds the group's number.
func (r *anchorRun) ended(code int, signal syscall.Signal) {
	r.Helper()
	group, process := r.command.Process.Pid, &nativeWatchdogProcess{r.command, syscall.Kill}
	empty := func() bool { living, err := livingMembers(group); return err == nil && living == 0 }
	timer := time.AfterFunc(anchorPatience, func() { _ = r.command.Process.Kill() })
	if process.killed() && signal == syscall.SIGKILL {
		if runtime.GOOS == "linux" && !eventually(empty) {
			r.Error("the watchdog's own KILL left a member of the group")
		}
		process.endGroup()
		if !empty() {
			r.Error("a member of the group is left")
			eventually(func() bool { _ = syscall.Kill(-group, syscall.SIGKILL); return empty() })
		}
		defer func() {
			if !eventually(func() bool { return errors.Is(syscall.Kill(-group, 0), syscall.ESRCH) }) {
				r.Error("the group is still there")
			}
		}()
	}
	_ = process.Wait()
	if !timer.Stop() {
		r.Error("the watchdog did not end")
	}
	r.waited = true
	status := r.command.ProcessState.Sys().(syscall.WaitStatus)
	if signal != 0 && (!status.Signaled() || status.Signal() != signal) || signal == 0 && (!status.Exited() || status.ExitStatus() != code) {
		r.Errorf("watchdog status %v", r.command.ProcessState)
	}
}

func (r *anchorRun) setClock(change time.Duration) {
	r.Helper()
	must(r.T, os.WriteFile(r.journal+".clock", []byte(change.String()), 0o600))
}

func (r *anchorRun) attempted(signals ...string) {
	r.Helper()
	raw, err := os.ReadFile(r.journal)
	must(r.T, err)
	if got := strings.Fields(string(raw)); !slices.Equal(got, signals) {
		r.Fatalf("signals %v, not %v", got, signals)
	}
}

func eventually(fact func() bool) bool {
	for end := time.Now().Add(anchorPatience); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if fact() {
			return true
		}
	}
	return fact()
}

func (r *anchorRun) exited(kind string, code, signal any) {
	r.Helper()
	message, ok := r.last[kind]
	if !ok || len(message) != 4 || message["code"] != code || message["signal"] != signal {
		r.Fatalf("%s: %v", kind, message)
	}
}

func TestWatchdogRunsOnlyAsLeaderWithAChannel(t *testing.T) {
	if Watchdog([]string{"argument"}) != watchdogMisplaced {
		t.Fatal("ran with an argument")
	}
	self, err := os.Executable()
	must(t, err)
	read, write, err := os.Pipe()
	must(t, err)
	defer read.Close()
	defer write.Close()
	for name, files := range map[string][]*os.File{
		"nothing": nil,
		"a pipe":  {read},
	} {
		command := exec.Command(self, WatchdogCommand)
		command.ExtraFiles, command.SysProcAttr = files, &syscall.SysProcAttr{Setpgid: true}
		if err := command.Run(); command.ProcessState == nil || command.ProcessState.ExitCode() != watchdogMisplaced {
			t.Errorf("%s for a channel: %v", name, err)
		}
	}
	// A shell leads a disposable group, so that a broken check ends only that.
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	must(t, err)
	theirs := os.NewFile(uintptr(pair[1]), "theirs")
	defer theirs.Close()
	must(t, unix.Close(pair[0])) // A watchdog that did run would end at once.
	shell := exec.Command("/bin/sh", "-c", `"$0" "$1"; echo $?`, self, WatchdogCommand)
	shell.ExtraFiles, shell.SysProcAttr = []*os.File{theirs}, &syscall.SysProcAttr{Setpgid: true}
	if output, err := shell.Output(); err != nil || string(output) != "2\n" {
		t.Fatalf("in another group: %q %v", output, err)
	}
}

func TestWatchdogRunsTheOnePreparedCommand(t *testing.T) {
	foreign, err := os.Open(os.DevNull)
	must(t, err)
	defer foreign.Close()
	r := newAnchorRun(t, "", foreign)
	input := bytes.Repeat([]byte{0, 255, 'A', '\n'}, 16*1024+1) // More than one message.
	prepare := anchorPrepare(r.directory, 5*time.Minute, input, "/bin/sh", "-c", `
cat
exec >&2
pwd
echo "$1"
for n in 3 4 5 6 7 8 9; do (: <&$n) 2>/dev/null && echo "descriptor $n"; done
ps -o pgid= -p $$ | tr -d ' '
/usr/bin/env | grep -v -e ^_ -e ^PWD= -e ^SHLVL= -e ^OLDPWD= | sort
exit 7`, "sh", "an argument λ")
	prepare.Environment = map[string]string{
		"PATH":     "/usr/bin:/bin",
		"SELECTED": "a=b c",
		"EMPTY":    "",
	}
	must(t, r.send(prepare))
	r.expect("prepared")
	must(t, r.order("start"))
	r.drain()
	r.told("ready", "exit", "close")
	r.exited("exit", 7.0, nil)
	r.exited("close", 7.0, nil)
	if !bytes.Equal(r.stdout, input) {
		t.Fatalf("%d bytes of output", len(r.stdout))
	}
	want := fmt.Sprintf("%s\nan argument λ\n%d\nEMPTY=\nPATH=/usr/bin:/bin\nSELECTED=a=b c\n", r.directory, r.command.Process.Pid)
	if string(r.stderr) != want {
		t.Fatalf("diagnostics %q, not %q", r.stderr, want)
	}
	r.ended(0, syscall.SIGKILL)
}

func TestWatchdogAddsNothingToTheEnvironment(t *testing.T) {
	r := newAnchorRun(t, "")
	prepare := anchorPrepare(r.directory, 5*time.Minute, nil, "/usr/bin/env")
	prepare.Environment = map[string]string{"ONLY": "this"}
	r.launch(prepare)
	r.drain()
	lines := slices.DeleteFunc(strings.Fields(string(r.stdout)), func(line string) bool {
		return runtime.GOOS == "darwin" && strings.HasPrefix(line, "__CF_USER_TEXT_ENCODING=") // The system adds it.
	})
	if !slices.Equal(lines, []string{"ONLY=this"}) {
		t.Fatalf("environment %q", lines)
	}
	empty := newAnchorRun(t, "")
	prepare.Environment = map[string]string{}
	empty.launch(prepare)
	empty.drain()
	if strings.Contains(string(empty.stdout), "FOREIGN") {
		t.Fatalf("environment %q", empty.stdout)
	}
}

// The engine starts its children with the low limit that it got itself.
func TestWatchdogRaisesTheCommandsLimitOfOpenFiles(t *testing.T) {
	var original syscall.Rlimit
	must(t, syscall.Getrlimit(syscall.RLIMIT_NOFILE, &original))
	if original.Max <= 512 {
		t.Skip("this machine has no higher limit")
	}
	low := original
	low.Cur = 256
	must(t, syscall.Setrlimit(syscall.RLIMIT_NOFILE, &low))
	r := newAnchorRun(t, "")
	must(t, syscall.Setrlimit(syscall.RLIMIT_NOFILE, &original))
	r.shell("ulimit -Sn")
	r.drain()
	if limit := strings.TrimSpace(string(r.stdout)); limit != "unlimited" {
		if value, err := strconv.Atoi(limit); err != nil || value <= 256 {
			t.Fatalf("limit %q", limit)
		}
	}
}

func TestWatchdogStartsNothingBeforeItsStart(t *testing.T) {
	for name, act := range map[string]func(*anchorRun){
		"stop":             func(r *anchorRun) { must(r.T, r.order("stop")) },
		"engine gone":      func(r *anchorRun) { must(r.T, r.channel.CloseWrite()) },
		"start is cut off": func(r *anchorRun) { r.cut(`{"type":"start","id":"` + anchorID + `"}`) },
		"repeated prepare": func(r *anchorRun) { must(r.T, r.send(anchorPrepare(r.directory, time.Minute, nil, "/bin/sh"))) },
		"another id": func(r *anchorRun) {
			must(r.T, r.send(watchdogControl{
				Type: "start",
				ID:   strings.Repeat("b", 64),
			}))
		},
		"another order": func(r *anchorRun) { must(r.T, r.order("signal")) },
		"no order":      func(r *anchorRun) { r.cut("PRIVATE_TEXT\n") },
		"endless line":  func(r *anchorRun) { r.cut(strings.Repeat("a", watchdogInputLimit+1)) },
	} {
		t.Run(name, func(t *testing.T) {
			r := newAnchorRun(t, "")
			must(t, r.send(anchorPrepare(r.directory, 5*time.Minute, nil, "/bin/sh", "-c", ": > started")))
			r.expect("prepared")
			act(r)
			r.drain()
			switch name {
			case "stop":
				r.told("stop-requested")
			case "engine gone", "start is cut off":
				r.told()
			case "repeated prepare":
				r.refusedWith(watchdogInvalidPrepare)
			case "another order":
				r.refusedWith(watchdogInvalidStart)
			default:
				r.refusedWith(watchdogInvalidControl)
			}
			r.ended(watchdogUnused, 0)
			if _, err := os.Lstat(filepath.Join(r.directory, "started")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("the command ran: %v", err)
			}
		})
	}
	t.Run("start without prepare", func(t *testing.T) {
		r := newAnchorRun(t, "")
		must(t, r.order("start"))
		if message, err := r.next(); err != nil || message["type"] != "error" || message["reason"] != watchdogInvalidControl {
			t.Fatal(message, err)
		}
		r.ended(watchdogUnused, 0)
	})
}

// cut writes text that may end in the middle of a line, and then no more.
func (r *anchorRun) cut(text string) {
	_, err := io.WriteString(r.channel, text)
	if err == nil {
		err = r.channel.CloseWrite()
	}
	// The watchdog may refuse the text before it has read all of it.
	if err != nil && !errors.Is(err, syscall.EPIPE) && !errors.Is(err, syscall.ENOTCONN) {
		r.Fatal(err)
	}
}

func (r *anchorRun) refusedWith(reason string) {
	r.Helper()
	r.told("error")
	if message := r.last["error"]; len(message) != 3 || message["reason"] != reason {
		r.Fatalf("diagnostic %v", message)
	}
}

func TestWatchdogStartsItsCommandOnce(t *testing.T) {
	r := newAnchorRun(t, "")
	r.shell("echo run >> runs; echo up; sleep 600")
	r.printed("up")
	must(t, r.order("start"))
	r.drain()
	r.refusedWith(watchdogInvalidStart)
	r.ended(0, syscall.SIGKILL)
	if runs, err := os.ReadFile(filepath.Join(r.directory, "runs")); err != nil || string(runs) != "run\n" {
		t.Fatalf("runs %q %v", runs, err)
	}
}

func TestWatchdogNamesNoDetailOfAFailedStart(t *testing.T) {
	r := newAnchorRun(t, "")
	must(t, r.send(anchorPrepare(r.directory, 5*time.Minute, nil, "/PRIVATE_PATH")))
	r.expect("prepared")
	must(t, r.order("start"))
	r.drain()
	r.refusedWith(watchdogCommandError)
	r.ended(watchdogUnused, 0)
}

// The command ends by KILL, its group by TERM, and what a member still says
// arrives before the close.
func TestWatchdogStopsTheCommandAndThenItsGroup(t *testing.T) {
	r := newAnchorRun(t, "")
	r.shell(`/bin/sh -c 'trap "echo tail; exit 0" TERM; echo up; while :; do sleep 0.05; done' & wait`)
	r.printed("up")
	must(t, r.order("stop"))
	must(t, r.order("stop")) // Counts once.
	r.drain()
	r.told("stop-requested", "exit", "close")
	r.exited("close", nil, float64(syscall.SIGKILL))
	if string(r.stdout) != "up\ntail\n" {
		t.Fatalf("output %q", r.stdout)
	}
	r.ended(0, syscall.SIGKILL)
}

const stubborn = `/bin/sh -c 'trap "" TERM HUP INT QUIT; : > deaf; echo up; while :; do sleep 1; done' & `

func TestWatchdogKillsAGroupThatIgnoresItsStop(t *testing.T) {
	r := newAnchorRun(t, "")
	r.shell(stubborn + "wait")
	r.printed("up")
	begin := time.Now()
	must(t, r.order("stop"))
	r.drain()
	if waited := time.Since(begin); waited < 500*time.Millisecond {
		t.Fatalf("no grace: %v", waited)
	}
	r.told("stop-requested", "exit") // The close was never seen, so it is not told.
	r.exited("exit", nil, float64(syscall.SIGKILL))
	r.ended(0, syscall.SIGKILL)
}

func TestWatchdogStopsWhatTheCommandLeftBehind(t *testing.T) {
	r := newAnchorRun(t, "")
	r.shell("sleep 600 & echo up; exit 3")
	r.drain()
	r.told("exit", "close")
	r.exited("exit", 3.0, nil)
	r.exited("close", 3.0, nil)
	r.ended(0, syscall.SIGKILL)

	r = newAnchorRun(t, "")
	r.shell(stubborn + "until [ -e deaf ]; do sleep 0.05; done; exit 3")
	r.drain()
	r.told("exit")
	r.exited("exit", 3.0, nil)
	r.ended(0, syscall.SIGKILL)

	// One that holds no pipe delays nothing and ends with the group.
	r = newAnchorRun(t, "")
	r.shell("sleep 600 >/dev/null 2>&1 & exit 0")
	r.drain()
	r.told("exit", "close")
	r.ended(0, syscall.SIGKILL)
}

func TestWatchdogDeadlineBoundsTheCommandAndTheDrain(t *testing.T) {
	// A command that was not started in time never is.
	r := newAnchorRun(t, "")
	must(t, r.send(anchorPrepare(r.directory, time.Second, nil, "/bin/sh", "-c", ": > started")))
	r.expect("prepared")
	r.drain()
	r.told("deadline")
	r.ended(watchdogUnused, 0)
	if _, err := os.Lstat(filepath.Join(r.directory, "started")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the command ran: %v", err)
	}

	r = newAnchorRun(t, "")
	r.launch(anchorPrepare(r.directory, 3*time.Second, nil, "/bin/sh", "-c", "sleep 600"))
	r.drain()
	r.told("deadline")
	r.ended(0, syscall.SIGKILL)

	// The grace alone would hold this drain for an hour.
	r = newAnchorRun(t, longGrace)
	prepare := anchorPrepare(r.directory, 5*time.Second, nil, "/bin/sh", "-c", stubborn+"wait")
	r.launch(prepare)
	r.printed("up")
	must(t, r.order("stop"))
	r.drain()
	r.told("stop-requested", "exit", "deadline")
	if early := time.Until(time.UnixMilli(prepare.Deadline)); early > 0 {
		t.Fatalf("ended %v before the deadline", early)
	}
	r.ended(0, syscall.SIGKILL)
	r.attempted("root", "TERM", "KILL")
}

func TestWatchdogNeverSignalsAgainAfterARefusal(t *testing.T) {
	for _, test := range []struct {
		name    string
		fault   string
		script  string
		act     func(*anchorRun)
		told    []string
		signals []string
	}{
		{"root", refuseRoot, "echo up; sleep 600", func(r *anchorRun) { must(r.T, r.order("stop")) },
			[]string{"stop-requested", "signal-refused"}, []string{"root"}},
		{"group", refuseTerm, "echo up; sleep 600", func(r *anchorRun) { must(r.T, r.order("stop")) },
			[]string{"stop-requested", "signal-refused"}, []string{"root", "TERM"}},
		{"last", refuseKill, "echo up", func(*anchorRun) {},
			[]string{"exit", "close", "signal-refused"}, []string{"KILL"}},
		{"engine gone", refuseKill, "echo up; sleep 600", func(r *anchorRun) { must(r.T, r.channel.CloseWrite()) },
			[]string{"signal-refused"}, []string{"KILL"}},
		{"report lost", refuseKill, "echo up; sleep 600", func(r *anchorRun) { must(r.T, r.channel.Close()) },
			nil, []string{"KILL"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Only the watchdog holds this pipe, so its end is the watchdog's.
			alive, held, err := os.Pipe()
			must(t, err)
			defer alive.Close()
			r := newAnchorRun(t, test.fault, held)
			must(t, held.Close())
			r.shell(test.script)
			r.printed("up")
			test.act(r)
			if test.told != nil {
				r.drain()
				r.told(test.told...)
			}
			must(t, alive.SetReadDeadline(time.Now().Add(anchorPatience)))
			if _, err := alive.Read(make([]byte, 1)); err != io.EOF {
				t.Fatalf("the watchdog did not end: %v", err)
			}
			// What the refusal left is this test's to end: the leader that nobody
			// has waited for still holds the group's number.
			_ = syscall.Kill(-r.command.Process.Pid, syscall.SIGKILL)
			r.ended(watchdogSignalRefused, 0)
			signals, err := os.ReadFile(r.journal)
			must(t, err)
			// The TERM for a possible holder of a pipe can precede an ordinary close.
			got := slices.DeleteFunc(strings.Fields(string(signals)), func(name string) bool {
				return test.name == "last" && name == "TERM"
			})
			if !slices.Equal(got, test.signals) {
				t.Fatalf("signals %v, not %v", got, test.signals)
			}
		})
	}
}

func TestWatchdogEndsWithItsGroupOnASignalFromOutside(t *testing.T) {
	for _, signal := range []syscall.Signal{syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP, syscall.SIGQUIT} {
		t.Run(signal.String(), func(t *testing.T) {
			r := newAnchorRun(t, "")
			r.shell(stubborn + "wait")
			r.printed("up")
			must(t, r.command.Process.Signal(signal))
			r.drain()
			r.told()
			r.ended(0, syscall.SIGKILL)
		})
	}
}

// The command is held while nobody reads, and nothing it wrote is lost.
func TestWatchdogHoldsACommandThatIsFasterThanItsReader(t *testing.T) {
	const size = 3 * 1024 * 1024
	r := newAnchorRun(t, "")
	r.shell(`head -c ` + strconv.Itoa(size) + ` /dev/zero | tr '\0' x; : > written; echo error >&2; exit 5`)
	r.waitUntilFull()
	if _, err := os.Lstat(filepath.Join(r.directory, "written")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("3 MiB fit into something: %v", err)
	}
	r.drain()
	r.told("exit", "close")
	r.exited("close", 5.0, nil)
	if len(r.stdout) != size || strings.Trim(string(r.stdout), "x") != "" || string(r.stderr) != "error\n" {
		t.Fatalf("%d bytes of output, diagnostics %q", len(r.stdout), r.stderr)
	}
	r.ended(0, syscall.SIGKILL)
}

// waitUntilFull waits until unread output lies in the channel.
func (r *anchorRun) waitUntilFull() {
	r.Helper()
	raw, err := r.channel.SyscallConn()
	must(r.T, err)
	if !eventually(func() bool {
		waiting := 0
		must(r.T, raw.Control(func(descriptor uintptr) {
			waiting, _, _ = unix.Recvfrom(int(descriptor), make([]byte, 4096), unix.MSG_PEEK|unix.MSG_DONTWAIT)
		}))
		return waiting == 4096
	}) {
		r.Fatal("no output")
	}
}

func TestWatchdogKeepsItsDeadlineWhileNobodyReads(t *testing.T) {
	r := newAnchorRun(t, "")
	r.launch(anchorPrepare(r.directory, 3*time.Second, nil, "/bin/sh", "-c", "exec cat /dev/zero"))
	r.waitUntilFull()
	r.ended(0, syscall.SIGKILL)
}

// A Mac that slept: its timers stood still and only the time of day went on.
func TestWatchdogEndsWhenTheTimeOfDayPassesTheDeadline(t *testing.T) {
	r := newAnchorRun(t, noFault)
	must(t, r.send(anchorPrepare(r.directory, 5*time.Minute, nil, "/bin/sh", "-c", ": > started")))
	r.expect("prepared")
	r.setClock(time.Hour)
	r.drain()
	r.told("deadline")
	r.ended(watchdogUnused, 0)

	r = newAnchorRun(t, noFault)
	r.shell("echo up; sleep 600")
	r.printed("up")
	r.setClock(time.Hour)
	r.drain()
	r.told("deadline")
	r.ended(0, syscall.SIGKILL)
	r.attempted("KILL")

	r = newAnchorRun(t, noFault)
	r.shell("exec cat /dev/zero")
	r.waitUntilFull()
	r.setClock(time.Hour)
	r.ended(0, syscall.SIGKILL)
	r.attempted("KILL")
}

func TestWatchdogKeepsItsDeadlineWhenTheClockIsSetBack(t *testing.T) {
	r := newAnchorRun(t, noFault)
	prepare := anchorPrepare(r.directory, 4*time.Second, nil, "/bin/sh", "-c", "sleep 600")
	must(t, r.send(prepare))
	r.expect("prepared")
	r.setClock(-time.Hour)
	must(t, r.order("start"))
	r.expect("ready")
	r.drain()
	r.told("deadline")
	if early := time.Until(time.UnixMilli(prepare.Deadline)); early > 0 {
		t.Fatalf("ended %v before the deadline", early)
	}
	r.ended(0, syscall.SIGKILL)
}

func TestWatchdogKeepsItsGraceWhileNobodyReads(t *testing.T) {
	r := newAnchorRun(t, noFault)
	r.shell(`/bin/sh -c 'trap "" TERM HUP INT QUIT; exec cat /dev/zero' & wait`)
	r.printed("\x00")
	begin := time.Now()
	must(t, r.order("stop"))
	for !slices.Contains(r.kinds, "stop-requested") {
		if !r.take() {
			t.Fatal("no answer to the stop")
		}
	}
	r.ended(0, syscall.SIGKILL) // The deadline is minutes away.
	if waited := time.Since(begin); waited < 500*time.Millisecond {
		t.Fatalf("no grace: %v", waited)
	}
	r.attempted("root", "TERM", "KILL")
}

func TestWatchdogEndsACommandThatWritesTooMuch(t *testing.T) {
	r := newAnchorRun(t, "")
	r.shell("head -c 4194304 /dev/zero; exit 0")
	r.drain()
	r.told("exit", "close")
	if len(r.stdout) != 4*1024*1024 {
		t.Fatalf("%d bytes at the limit", len(r.stdout))
	}
	r.ended(0, syscall.SIGKILL)

	r = newAnchorRun(t, "")
	r.shell("head -c 4194304 /dev/zero; echo x >&2; sleep 600")
	r.drain()
	r.told("output-limit")
	if len(r.stdout)+len(r.stderr) > 4*1024*1024 {
		t.Fatalf("%d bytes over the limit", len(r.stdout)+len(r.stderr))
	}
	r.ended(0, syscall.SIGKILL)
}

func TestWatchdogTakesAnUnreadInputForNoFailure(t *testing.T) {
	r := newAnchorRun(t, "")
	r.launch(anchorPrepare(r.directory, 5*time.Minute, make([]byte, watchdogStdinBytes), "/bin/sh", "-c", "exec <&-; echo diagnostic >&2; exit 91"))
	r.drain()
	r.told("exit", "close")
	r.exited("close", 91.0, nil)
	if string(r.stderr) != "diagnostic\n" {
		t.Fatalf("diagnostics %q", r.stderr)
	}
	r.ended(0, syscall.SIGKILL)
}

// The engine's own half of the channel, over the real watchdog.
type anchorClock struct{}

func (anchorClock) Now() time.Time { return time.Now() }

var anchorStages = []string{"started", "prepared", "running", "blocked", "draining"}

// anchorEngine is an engine that brings its watchdog to one stage, tells the
// watchdog's process number and waits to be killed.
func anchorEngine(stage, directory, journal string) int {
	helper, err := startAnchorHelper(directory, nil, longGrace, journal)
	if err != nil {
		return 1
	}
	steps := func() error {
		if stage == "started" {
			return nil
		}
		script := stubborn + "wait"
		if stage == "blocked" {
			script = "echo up; exec cat /dev/zero"
		}
		if err := helper.send(anchorPrepare(directory, 9*time.Minute, nil, "/bin/sh", "-c", ": > started; "+script)); err != nil {
			return err
		}
		if err := helper.until("prepared"); err != nil || stage == "prepared" {
			return err
		}
		if err := helper.order("start"); err != nil {
			return err
		}
		if err := helper.until("stdout"); err != nil || stage != "draining" {
			return err
		}
		if err := helper.order("stop"); err != nil {
			return err
		}
		return helper.until("exit")
	}
	if steps() != nil {
		_ = syscall.Kill(-helper.command.Process.Pid, syscall.SIGKILL)
		return 1
	}
	fmt.Println(helper.command.Process.Pid)
	time.Sleep(time.Hour)
	return 1
}

// Nothing tells the watchdog but the end of the channel: the deadline is minutes
// away, the grace an hour, and nobody signals the group.
func TestWatchdogEndsItsGroupWhenTheEngineIsKilled(t *testing.T) {
	self, err := os.Executable()
	must(t, err)
	for _, stage := range anchorStages {
		t.Run(stage, func(t *testing.T) {
			directory := t.TempDir()
			engine := exec.Command(self, "watchdog-engine", stage, directory, filepath.Join(directory, "signals"))
			output, err := engine.StdoutPipe()
			must(t, err)
			must(t, engine.Start())
			line, err := bufio.NewReader(output).ReadString('\n')
			_ = engine.Process.Kill() // SIGKILL: the engine closes nothing itself.
			_ = engine.Wait()
			must(t, err)
			group, err := strconv.Atoi(strings.TrimSpace(line))
			must(t, err)
			if !eventually(func() bool { return errors.Is(syscall.Kill(-group, 0), syscall.ESRCH) }) {
				t.Fatal("the group outlived the engine")
			}
			_, err = os.Lstat(filepath.Join(directory, "started"))
			if ran := err == nil; ran != (stage != "started" && stage != "prepared") {
				t.Fatalf("the command ran: %v", ran)
			}
		})
	}
}
