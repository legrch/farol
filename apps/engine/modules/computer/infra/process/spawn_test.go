//go:build unix

package process

import (
	"bufio"
	"bytes"
	"context"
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
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	processcontract "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/process"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/fence"
)

// CPU-only syscall/clock values: no OS group is queried or signalled here.
func TestWatchdogGroupObservationIsBoundedReadOnlyAndFailsClosed(t *testing.T) {
	for _, mode := range []string{"gone", "reaped-later", "alive-or-reused", "denied", "unexpected"} {
		t.Run(mode, func(t *testing.T) {
			now := time.Unix(1, 0)
			calls := 0
			result := observeWatchdogGroupGone(1234, now.Add(25*time.Millisecond), func(pid int, sig syscall.Signal) error {
				calls++
				if pid != -1234 || sig != 0 {
					t.Fatal("cleanup probe sent an effect")
				}
				switch mode {
				case "gone":
					return syscall.ESRCH
				case "reaped-later":
					if calls > 1 {
						return syscall.ESRCH
					}
					return nil
				case "denied":
					return syscall.EPERM
				case "unexpected":
					return errors.New("controlled query failure")
				default:
					return nil
				}
			}, func() time.Time { return now }, func(d time.Duration) { now = now.Add(d) })
			if result != (mode == "gone" || mode == "reaped-later") || calls > 4 {
				t.Fatal("group existence/error became cleanup proof or unbounded polling", result, calls)
			}
		})
	}
	if observeWatchdogGroupGone(0, time.Time{}, nil, nil, nil) {
		t.Fatal("unsafe group identity accepted")
	}
}

func TestChildGroupWitnessNeverPromotesDescendantsOrUnknownWait(t *testing.T) {
	for _, bad := range []bool{false, true} {
		code := 0
		root := &ownedDouble{result: make(chan waited, 1)}
		child := &Child{handle: "group-observation", process: root, supervisor: processdomain.SupervisorRunning, root: processdomain.RootRunning, done: make(chan struct{}), signalUnknown: bad}
		root.result <- waited{result: exit{Code: &code, Waited: true, Drained: true, supervisorExited: true, groupGone: true}}
		child.wait()
		out, err := child.Read(context.Background(), client.Window{})
		if err != nil || (out.GroupCleanup == processdomain.CleanupConfirmed) == bad || out.DescendantCleanup != processdomain.CleanupUnverified {
			t.Fatal("group proof repaired unknown control or became arbitrary descendant proof", out, err)
		}
	}
}

// watchdogTransport is one real watchdog as the engine starts it, with the
// engine's own decoder and Child over it. The commands are not confined.
type watchdogTransport struct {
	*testing.T
	*nativeWatchdogProcess
	ctx       context.Context
	directory string
	waits     atomic.Int32
	child     *watchdogChild
	observed  *Child
	witness   *witness
}

func (f *watchdogTransport) Wait() error {
	f.waits.Add(1)
	return f.nativeWatchdogProcess.Wait()
}

type watchdogStart func(ctx context.Context, image, directory string, check func() error) (watchdogProcess, watchdogChannel, error)

// ownImage is the path that a measurement of this test binary accepts: macOS
// keeps the temporary directory of a test build behind a symlink.
func ownImage(t *testing.T) string {
	t.Helper()
	image, err := os.Executable()
	must(t, err)
	image, err = filepath.EvalSymlinks(image)
	must(t, err)
	return image
}

func newWatchdogTransport(t *testing.T, start watchdogStart) *watchdogTransport {
	t.Helper()
	image := ownImage(t)
	directory, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), anchorPatience)
	t.Cleanup(cancel)
	checks := 0
	process, channel, err := start(ctx, image, directory, func() error { checks++; return ctx.Err() })
	must(t, err)
	command := process.(*nativeWatchdogProcess).command
	if _, socket := channel.(*net.UnixConn); !socket || checks != 1 || command.Path != image || len(command.Args) != 2 || command.Args[1] != WatchdogCommand ||
		command.Env == nil || len(command.Env) != 0 || command.Dir != directory || len(command.ExtraFiles) != 1 ||
		command.Cancel != nil || command.WaitDelay != time.Second || !command.SysProcAttr.Setpgid {
		t.Errorf("not the one start of the engine's image: %d checks, %+v", checks, command)
	}
	return watchTransport(ctx, t, process.(*nativeWatchdogProcess), channel, directory)
}

func watchTransport(ctx context.Context, t *testing.T, process *nativeWatchdogProcess, channel watchdogChannel, directory string) *watchdogTransport {
	f := &watchdogTransport{T: t, nativeWatchdogProcess: process, ctx: ctx, directory: directory}
	f.observed = &Child{handle: "transport", supervisor: processdomain.SupervisorRunning, root: processdomain.RootRunning,
		group: processdomain.CleanupPending, descendants: processdomain.CleanupPending, done: make(chan struct{})}
	deadline, _ := ctx.Deadline()
	f.witness = &witness{watchdogChannel: channel, group: process.command.Process.Pid, over: make(chan struct{})}
	f.child = newWatchdogChild(f, f.witness, deadline, anchorClock{}, output{f.observed, false}, output{f.observed, true})
	f.child.id, f.observed.process = anchorID, f.child
	go f.child.receive()
	go f.observed.wait()
	t.Cleanup(func() {
		f.child.close()
		f.settle()
		f.witness.looking.Wait()
		if t.Failed() {
			t.Log(f.witness.story())
		}
	})
	return f
}

// witness writes down when the engine heard each message, and who is in the
// watchdog's group while that group is being stopped. A failed test tells it: a
// close that never came has a holder of an output pipe, and this names it.
type witness struct {
	watchdogChannel
	group   int
	over    chan struct{} // Closed at the end of the channel.
	looking sync.WaitGroup

	mutex sync.Mutex
	rest  []byte
	stop  time.Time // The first sign that the group gets its TERM now.
	seen  []sight
}

type sight struct {
	from, to time.Time
	text     string
	members  []int
}

func (w *witness) Read(buffer []byte) (int, error) {
	n, err := w.watchdogChannel.Read(buffer)
	w.mutex.Lock()
	defer w.mutex.Unlock()
	now := time.Now()
	w.rest = append(w.rest, buffer[:n]...)
	for {
		line, rest, whole := bytes.Cut(w.rest, []byte("\n"))
		if !whole {
			break
		}
		w.rest = rest
		var event watchdogEvent
		_ = json.Unmarshal(line, &event)
		text := event.Type
		if event.Data != nil {
			text = fmt.Sprintf("%s, %d characters of base64", text, len(*event.Data))
		}
		w.seen = append(w.seen, sight{from: now, to: now, text: text})
		if w.stop.IsZero() && (event.Type == "stop-requested" || event.Type == "exit") {
			w.stop = now
			w.looking.Add(1)
			go w.look()
		}
	}
	if err != nil {
		w.seen = append(w.seen, sight{from: now, to: now, text: "end of the channel: " + err.Error()})
		select {
		case <-w.over:
		default:
			close(w.over)
		}
	}
	return n, err
}

// look asks for the group at the stop and twice more within the grace, as long as
// the watchdog is there.
func (w *witness) look() {
	defer w.looking.Done()
	for _, after := range []time.Duration{0, 250 * time.Millisecond, 420 * time.Millisecond} {
		select {
		case <-w.over:
			return
		case <-time.After(time.Until(w.stop.Add(after))):
		}
		now := sight{from: time.Now()}
		raw, err := exec.Command("/bin/sh", "-c", "uptime; ps -A -o pgid=,pid=,ppid=,stat=,etime=,args=").Output()
		now.to = time.Now()
		load, processes, _ := strings.Cut(string(raw), "\n")
		now.text = fmt.Sprintf("the group (pgid pid ppid stat etime args), %s, %v", strings.TrimSpace(load), err)
		for line := range strings.Lines(processes) {
			fields := strings.Fields(line)
			if len(fields) < 2 || fields[0] != strconv.Itoa(w.group) {
				continue
			}
			pid, _ := strconv.Atoi(fields[1])
			now.members = append(now.members, pid)
			now.text += "\n\t\t" + strings.Join(fields[:min(len(fields), 14)], " ")
		}
		w.mutex.Lock()
		w.seen = append(w.seen, now)
		w.mutex.Unlock()
	}
}

func (w *witness) story() string {
	w.mutex.Lock()
	defer w.mutex.Unlock()
	text := fmt.Sprintf("watchdog %d, in milliseconds from its stop. Without a close, whoever is left beside it in the group at the last look held a pipe; "+
		"with nobody left, the watchdog did not see the end of its pipes in time or the holder had left the group:", w.group)
	for _, sight := range w.seen {
		text += fmt.Sprintf("\n\t%d..%d %s", sight.from.Sub(w.stop).Milliseconds(), sight.to.Sub(w.stop).Milliseconds(), sight.text)
	}
	return text
}

func (f *watchdogTransport) settle() {
	f.Helper()
	select {
	case <-f.observed.done:
	case <-time.After(anchorPatience):
		f.Fatal("the watchdog did not end")
	}
}

func (f *watchdogTransport) prepare(prepare watchdogPrepare) {
	f.Helper()
	must(f.T, f.child.send(f.ctx, prepare))
	must(f.T, f.child.await(f.ctx, f.child.prepared))
}

func (f *watchdogTransport) shell(script string) watchdogPrepare {
	return anchorPrepare(f.directory, anchorPatience, nil, "/bin/sh", "-c", script)
}

func (f *watchdogTransport) run(prepare watchdogPrepare) {
	f.Helper()
	f.prepare(prepare)
	must(f.T, f.child.send(f.ctx, watchdogControl{Type: "start", ID: anchorID}))
	must(f.T, f.child.await(f.ctx, f.child.ready))
}

func (f *watchdogTransport) read(window client.Window) *processdomain.Observation {
	f.Helper()
	out, err := f.observed.Read(f.ctx, window)
	must(f.T, err)
	return out
}

// printed waits until the running command wrote exactly text.
func (f *watchdogTransport) printed(text string) {
	f.Helper()
	if !eventually(func() bool { return string(f.read(client.Window{}).Stdout) == text }) {
		f.Fatalf("not %q", f.read(client.Window{}).Stdout)
	}
	if out := f.read(client.Window{}); out.Root != processdomain.RootRunning || out.Supervisor != processdomain.SupervisorRunning || out.OutputDrained || out.CancelRequested {
		f.Fatalf("not running: %+v", out)
	}
}

func (f *watchdogTransport) cancel() {
	f.Helper()
	receipt, err := f.observed.Cancel(f.ctx)
	if err != nil || receipt.Status != processdomain.CancelStatusRequested || receipt.Handle != f.observed.Handle() {
		f.Fatal(receipt, err)
	}
}

// ended is what the engine knows after a command that ran: the watchdog killed
// its group and itself, once, and nothing is claimed of an escaped descendant.
func (f *watchdogTransport) ended() *processdomain.Observation {
	f.Helper()
	f.settle()
	out := f.read(client.Window{})
	status := f.command.ProcessState.Sys().(syscall.WaitStatus)
	if !status.Signaled() || status.Signal() != syscall.SIGKILL || out.Supervisor != processdomain.SupervisorExited || out.Root != processdomain.RootExited ||
		!out.Waited || !out.OutputDrained || out.OutputLimitReached || out.TimedOut || out.AuthorityLost ||
		out.GroupCleanup != processdomain.CleanupConfirmed || out.DescendantCleanup != processdomain.CleanupUnverified {
		f.Fatalf("watchdog %v, %+v", f.command.ProcessState, out)
	}
	if _, err := f.child.Wait(); err == nil || f.waits.Load() != 1 {
		f.Fatal("a second wait reached the watchdog", err)
	}
	return out
}

func TestStartedWatchdogKeepsStreamsAndExitCode(t *testing.T) {
	input := bytes.Repeat([]byte{0, 255, 'A', '\n'}, 16*1024+1) // More than one message.
	for _, code := range []int{0, 7} {
		f := newWatchdogTransport(t, startWatchdog)
		prepare := f.shell(`[ "$PWD" = "$EXPECTED" ] || exit 91
[ "$1" = "opaque argument λ" ] || exit 92
cat; printf '\000\377ERR\n' >&2; exit "$2"`)
		prepare.Args = append(prepare.Args, "sh", "opaque argument λ", strconv.Itoa(code))
		prepare.Environment["EXPECTED"], prepare.Stdin = f.directory, base64.StdEncoding.EncodeToString(input)
		f.run(prepare)
		out := f.ended()
		var stdout []byte
		for len(stdout) < len(input) {
			page := f.read(client.Window{StdoutOffset: uint64(len(stdout))})
			if len(page.Stdout) == 0 {
				break
			}
			stdout = append(stdout, page.Stdout...)
		}
		if out.ExitCode == nil || *out.ExitCode != code || out.ExitSignal != 0 || out.CancelRequested ||
			!bytes.Equal(stdout, input) || out.StdoutBytes != uint64(len(input)) || string(out.Stderr) != "\x00\xffERR\n" {
			t.Fatalf("exit %d: %d of %d bytes, %q, %+v", code, len(stdout), len(input), out.Stderr, out)
		}
	}
}

func TestStartedWatchdogClaimsNothingOfACommandThatNeverRan(t *testing.T) {
	for _, stop := range []bool{false, true} {
		f := newWatchdogTransport(t, startWatchdog)
		f.prepare(f.shell(": > started"))
		if stop {
			// The end of the channel may overtake the answer to the stop.
			var failure *processdomain.NativeFailure
			if err := f.child.Kill(); err != nil && (!errors.As(err, &failure) || !failure.Unknown) {
				t.Fatal(err)
			}
		} else {
			f.child.close()
		}
		f.settle()
		out := f.read(client.Window{})
		f.child.mutex.Lock()
		started, uncertain, answered := f.child.startSent || f.child.readySeen || f.child.rootExited, f.child.uncertain, f.child.stopSeen
		f.child.mutex.Unlock()
		if started || !uncertain || answered != stop || out.Waited || out.OutputDrained || out.ExitCode != nil || out.ExitSignal != 0 ||
			out.StdoutBytes+out.StderrBytes != 0 || out.GroupCleanup != processdomain.CleanupUnverified || out.DescendantCleanup != processdomain.CleanupUnverified {
			t.Fatalf("stop %v: %v %v %+v", stop, uncertain, answered, out)
		}
		if status := f.command.ProcessState; !status.Exited() || status.ExitCode() != watchdogUnused {
			t.Fatal(status)
		}
		if _, err := os.Lstat(filepath.Join(f.directory, "started")); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("the command ran", err)
		}
	}
}

// holder starts a child that holds both output pipes and goes on only when that
// child runs its own program. The stop signals the group once: a child that is
// just being started may miss it, as TestWatchdogClaimsNoCloseOverALateHolder
// tells, so nobody here says "ready" before.
const holder = `mkfifo hold
awk 'BEGIN { print "held" > "held"; close("held"); getline < "hold" }' &
until [ -s held ]; do sleep 0.05; done
`

// member is a process of the command's group that says a last word on TERM.
func (f *watchdogTransport) member(last string) string {
	f.Helper()
	must(f.T, os.WriteFile(filepath.Join(f.directory, "member.sh"), []byte(`trap "echo final; echo final >&2; `+last+`exit 0" TERM
`+holder+`echo ready >&2; echo ready; : > up; wait`), 0o600))
	return "/bin/sh member.sh & "
}

func TestStartedWatchdogEndsTheWholeGroup(t *testing.T) {
	for name, test := range map[string]struct {
		member         bool
		script, output string
		cancel         bool
	}{
		"cancelled":     {true, "wait", "ready\nfinal\n", true},
		"left behind":   {true, "until [ -e up ]; do sleep 0.05; done; exit 7", "ready\nfinal\n", false},
		"open pipe":     {false, "sleep 600 & echo done >&2; echo done; exit 7", "done\n", false},
		"nobody behind": {false, "echo done >&2; echo done; exit 7", "done\n", false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newWatchdogTransport(t, startWatchdog)
			if test.member {
				test.script = f.member("") + test.script
			}
			f.run(f.shell(test.script))
			if test.cancel {
				f.printed("ready\n")
				f.cancel()
			}
			out := f.ended()
			f.child.mutex.Lock()
			closed, uncertain, answered := f.child.rootClosed, f.child.uncertain, f.child.stopSeen
			f.child.mutex.Unlock()
			if !closed || uncertain || answered != test.cancel || out.CancelRequested != test.cancel ||
				string(out.Stdout) != test.output || string(out.Stderr) != test.output {
				t.Fatalf("%v %v %v %q %q", closed, uncertain, answered, out.Stdout, out.Stderr)
			}
			if test.cancel && (out.ExitCode != nil || out.ExitSignal != int(syscall.SIGKILL)) ||
				!test.cancel && (out.ExitCode == nil || *out.ExitCode != 7 || out.ExitSignal != 0) {
				t.Fatalf("exit %+v", out)
			}
		})
	}
}

// A member that the group gets after its one TERM holds the pipes until the KILL.
// The watchdog then never saw their end and tells no close, so the engine keeps
// the exit and the output and claims neither a drain nor a cleanup.
func TestWatchdogClaimsNoCloseOverALateHolder(t *testing.T) {
	f := newWatchdogTransport(t, startWatchdog)
	f.run(f.shell(f.member(`sleep 600 & echo \$! > late; `) + "wait"))
	f.printed("ready\n")
	begin := time.Now()
	f.cancel()
	f.settle()
	if waited := time.Since(begin); waited < 500*time.Millisecond {
		t.Errorf("no grace: %v", waited)
	}
	out := f.read(client.Window{})
	status := f.command.ProcessState.Sys().(syscall.WaitStatus)
	f.child.mutex.Lock()
	closed, uncertain, answered := f.child.rootClosed, f.child.uncertain, f.child.stopSeen
	f.child.mutex.Unlock()
	if !status.Signaled() || status.Signal() != syscall.SIGKILL || closed || !uncertain || !answered {
		t.Errorf("watchdog %v: %v %v %v", f.command.ProcessState, closed, uncertain, answered)
	}
	if out.Root != processdomain.RootExited || !out.Waited || out.ExitCode != nil || out.ExitSignal != int(syscall.SIGKILL) || !out.CancelRequested ||
		string(out.Stdout) != "ready\nfinal\n" || string(out.Stderr) != "ready\nfinal\n" {
		t.Errorf("the told exit or output is lost: %+v", out)
	}
	if out.Supervisor != processdomain.SupervisorUnknown || out.OutputDrained || out.OutputLimitReached || out.TimedOut || out.AuthorityLost ||
		out.GroupCleanup != processdomain.CleanupUnverified || out.DescendantCleanup != processdomain.CleanupUnverified {
		t.Errorf("claimed without a close: %+v", out)
	}
	raw, err := os.ReadFile(filepath.Join(f.directory, "late"))
	must(t, err)
	late, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	must(t, err)
	if !eventually(func() bool { return errors.Is(syscall.Kill(-f.command.Process.Pid, 0), syscall.ESRCH) }) {
		t.Error("a member of the group is left")
	}
	// What a failed test tells names the holder.
	f.witness.looking.Wait()
	if !slices.ContainsFunc(f.witness.seen, func(sight sight) bool { return slices.Contains(sight.members, late) }) {
		t.Errorf("the holder %d was not seen", late)
	}
	t.Log(f.witness.story())
}

// Every process is asked for by the number that it wrote itself and is only
// looked at: the one stop goes through the engine's Child.
func TestStartedWatchdogEndsAnOrdinaryTree(t *testing.T) {
	f := newWatchdogTransport(t, startWatchdog)
	must(t, os.WriteFile(filepath.Join(f.directory, "leaf.sh"), []byte(`trap "echo leaf-final; exit 0" TERM
`+holder+`echo $$ > leaf; wait`), 0o600))
	must(t, os.WriteFile(filepath.Join(f.directory, "middle.sh"), []byte(`trap : TERM
/bin/sh leaf.sh & leaf=$!
echo $$ > middle
wait $leaf; status=$?
if [ $status -gt 128 ]; then wait $leaf; status=$?; fi
echo leaf-waited-$status`), 0o600))
	f.run(f.shell(`/bin/sh middle.sh & echo $$ > root
until [ -s leaf ] && [ -s middle ]; do sleep 0.05; done; echo ready; wait`))
	f.printed("ready\n")
	helper := f.command.Process.Pid
	tree := map[int]bool{helper: true}
	for _, name := range []string{"root", "middle", "leaf"} {
		raw, err := os.ReadFile(filepath.Join(f.directory, name))
		must(t, err)
		pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
		must(t, err)
		group, err := syscall.Getpgid(pid)
		if err != nil || group != helper || pid <= 1 || tree[pid] {
			t.Fatal(name, pid, "is not another member of", helper, group, err)
		}
		tree[pid] = true
	}
	f.cancel()
	out := f.ended()
	if out.ExitCode != nil || out.ExitSignal != int(syscall.SIGKILL) || !out.CancelRequested || string(out.Stdout) != "ready\nleaf-final\nleaf-waited-0\n" || len(out.Stderr) != 0 {
		t.Fatalf("%+v %q %q", out, out.Stdout, out.Stderr)
	}
	for pid := range tree {
		if !eventually(func() bool { _, err := syscall.Getpgid(pid); return errors.Is(err, syscall.ESRCH) }) {
			t.Error("still there", pid)
		}
	}
}

func TestWatchdogStatusOfARefusedSignalIsUnknown(t *testing.T) {
	for script, unknown := range map[string]bool{"exit 0": false, "exit 2": false, "kill -KILL $$": false, "exit " + strconv.Itoa(watchdogSignalRefused): true} {
		command := exec.Command("/bin/sh", "-c", script)
		must(t, command.Start())
		err := (&nativeWatchdogProcess{command, syscall.Kill}).Wait()
		var failure *processdomain.NativeFailure
		if (err != nil) != unknown || unknown && (!errors.As(err, &failure) || !failure.Unknown) {
			t.Errorf("%s: %v", script, err)
		}
	}
}

// quietChannel loses the watchdog's report of a refused signal.
type quietChannel struct {
	watchdogChannel
	lines *bufio.Reader
	rest  []byte
	lost  bool
}

func (c *quietChannel) Read(buffer []byte) (int, error) {
	for len(c.rest) == 0 {
		line, err := c.lines.ReadBytes('\n')
		if err != nil {
			return 0, err
		}
		if bytes.Contains(line, []byte("signal-refused")) {
			c.lost = true
			continue
		}
		c.rest = line
	}
	n := copy(buffer, c.rest)
	c.rest = c.rest[n:]
	return n, nil
}

// The last KILL is refused after the close was told. The command's own result
// stays as told; only what became of its group is not known.
func TestWatchdogRefusalKeepsTheToldResultWhenItsReportIsLost(t *testing.T) {
	directory, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), anchorPatience)
	t.Cleanup(cancel)
	helper, err := startAnchorHelper(directory, nil, refuseKill, filepath.Join(directory, "signals"))
	must(t, err)
	channel := &quietChannel{watchdogChannel: helper.channel, lines: bufio.NewReader(helper.channel)}
	f := watchTransport(ctx, t, &nativeWatchdogProcess{helper.command, syscall.Kill}, channel, directory)
	f.run(f.shell("echo done; echo done >&2; exit 7"))
	f.settle()
	out := f.read(client.Window{})
	if !channel.lost || f.command.ProcessState.ExitCode() != watchdogSignalRefused {
		t.Fatalf("no lost refusal: %v", f.command.ProcessState)
	}
	if out.Root != processdomain.RootExited || !out.Waited || !out.OutputDrained || out.ExitCode == nil || *out.ExitCode != 7 || out.ExitSignal != 0 ||
		string(out.Stdout) != "done\n" || string(out.Stderr) != "done\n" {
		t.Fatalf("the told result changed: %+v", out)
	}
	if out.Supervisor != processdomain.SupervisorUnknown || out.GroupCleanup != processdomain.CleanupUnverified || out.DescendantCleanup != processdomain.CleanupUnverified {
		t.Fatalf("a cleanup was claimed: %+v", out)
	}
}

// lasting is a member of the group that no TERM ends and that holds no pipe. It
// leaves when it is let go.
const lasting = `/bin/sh -c 'trap "" TERM; : > there; until [ -e go ]; do sleep 0.05; done' >/dev/null 2>&1 &
until [ -e there ]; do sleep 0.05; done
`

func (f *watchdogTransport) letGo() {
	f.Helper()
	must(f.T, os.WriteFile(filepath.Join(f.directory, "go"), nil, 0o600))
	if !eventually(func() bool { return errors.Is(syscall.Kill(-f.command.Process.Pid, 0), syscall.ESRCH) }) {
		f.Error("a member of the group is left")
	}
}

// newBrokenTransport has a watchdog with one fault and counts what the engine
// itself signals. The answer of kill stands in for the kernel's.
func newBrokenTransport(t *testing.T, fault string, kill func(int, syscall.Signal) error) (*watchdogTransport, *atomic.Int32) {
	t.Helper()
	directory, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), anchorPatience)
	t.Cleanup(cancel)
	helper, err := startAnchorHelper(directory, nil, fault, filepath.Join(directory, "signals"))
	must(t, err)
	signals := &atomic.Int32{}
	return watchTransport(ctx, t, &nativeWatchdogProcess{helper.command, func(pid int, signal syscall.Signal) error {
		signals.Add(1)
		if pid != -helper.command.Process.Pid || signal != syscall.SIGKILL {
			t.Errorf("signalled %d with %v", pid, signal)
			return syscall.EPERM
		}
		return kill(pid, signal)
	}}, helper.channel, directory), signals
}

// The watchdog's KILL ends the watchdog and misses a living member, as on macOS
// one that is just being forked. The engine ends that member.
func TestEngineEndsWhoTheWatchdogsKillMissed(t *testing.T) {
	t.Run("after the close", func(t *testing.T) {
		f, signals := newBrokenTransport(t, killItself, syscall.Kill)
		f.run(f.shell(lasting + "echo done; exit 7"))
		out := f.ended() // The cleanup is confirmed.
		if signals.Load() == 0 || out.ExitCode == nil || *out.ExitCode != 7 || string(out.Stdout) != "done\n" {
			t.Fatalf("%d signals, %+v", signals.Load(), out)
		}
	})
	t.Run("after too much output", func(t *testing.T) {
		f, signals := newBrokenTransport(t, killItself, syscall.Kill)
		f.run(f.shell(lasting + "head -c 4194305 /dev/zero; sleep 600"))
		f.settle()
		out := f.read(client.Window{})
		if signals.Load() == 0 || !out.OutputLimitReached || out.Supervisor != processdomain.SupervisorUnknown || out.OutputDrained ||
			out.GroupCleanup != processdomain.CleanupUnverified || out.DescendantCleanup != processdomain.CleanupUnverified {
			t.Errorf("%d signals, %+v", signals.Load(), out)
		}
		if !eventually(func() bool { return errors.Is(syscall.Kill(-f.command.Process.Pid, 0), syscall.ESRCH) }) {
			t.Error("a member of the group is left")
			f.letGo()
		}
	})
}

// A member that outlives the bound is told as it is. A signal that was refused to
// the engine is not repeated.
func TestEngineClaimsNoCleanupOfAMemberThatStays(t *testing.T) {
	for name, answer := range map[string]error{"no effect": nil, "refused": syscall.EPERM} {
		t.Run(name, func(t *testing.T) {
			f, signals := newBrokenTransport(t, killItself, func(int, syscall.Signal) error { return answer })
			begin := time.Now()
			f.run(f.shell(lasting + "echo done; exit 7"))
			f.settle()
			waited := time.Since(begin)
			defer f.letGo()
			if living, err := livingMembers(f.command.Process.Pid); err != nil || living == 0 {
				t.Errorf("nobody stayed: %v", err)
			}
			if waited < watchdogGroupBound || waited > anchorPatience/2 || (signals.Load() > 1) != (answer == nil) || signals.Load() == 0 {
				t.Errorf("%d signals in %v", signals.Load(), waited)
			}
			out := f.read(client.Window{})
			if out.Root != processdomain.RootExited || !out.Waited || !out.OutputDrained || out.ExitCode == nil || *out.ExitCode != 7 || string(out.Stdout) != "done\n" {
				t.Errorf("the told result changed: %+v", out)
			}
			if out.GroupCleanup != processdomain.CleanupUnverified || out.DescendantCleanup != processdomain.CleanupUnverified {
				t.Errorf("a cleanup was claimed: %+v", out)
			}
		})
	}
}

func TestEngineSignalsNothingAfterAWatchdogsRefusal(t *testing.T) {
	for fault, end := range map[string]func(*watchdogTransport){
		refuseRoot: func(f *watchdogTransport) { _ = f.child.Kill() },
		refuseTerm: func(f *watchdogTransport) { _ = f.child.Kill() },
		refuseKill: func(f *watchdogTransport) { f.child.close() },
	} {
		t.Run(fault, func(t *testing.T) {
			f, signals := newBrokenTransport(t, fault, syscall.Kill)
			f.run(f.shell(lasting + "echo up; until [ -e go ]; do sleep 0.05; done"))
			f.printed("up\n")
			end(f)
			f.settle()
			defer f.letGo()
			living, err := livingMembers(f.command.Process.Pid)
			if err != nil || living == 0 || signals.Load() != 0 || f.command.ProcessState.ExitCode() != watchdogSignalRefused {
				t.Errorf("%d signals, %d left, %v, watchdog %v", signals.Load(), living, err, f.command.ProcessState)
			}
			if out := f.read(client.Window{}); out.Supervisor != processdomain.SupervisorUnknown || out.GroupCleanup != processdomain.CleanupUnverified {
				t.Errorf("claimed after a refusal: %+v", out)
			}
		})
	}
}

// A dead leader that nobody has waited for holds the group's number and is no
// living member. What kill answers for it differs, so kill does not decide.
func TestDeadLeaderHoldsItsGroupAndIsNoLivingMember(t *testing.T) {
	command := exec.Command("/bin/sh", "-c", "read line; exit 3")
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	input, err := command.StdinPipe()
	must(t, err)
	must(t, command.Start())
	process := &nativeWatchdogProcess{command, syscall.Kill}
	if living, err := livingMembers(process.group()); err != nil || living != 1 {
		t.Error("not one living member", living, err)
	}
	must(t, input.Close())
	if process.killed() {
		t.Error("an exit is no signal")
	}
	if living, err := livingMembers(process.group()); err != nil || living != 0 {
		t.Error("a zombie lives", living, err)
	}
	var answer error
	if runtime.GOOS == "darwin" {
		answer = syscall.EPERM
	}
	if err := syscall.Kill(-process.group(), 0); !errors.Is(err, answer) {
		t.Error("the kernel's answer for zombies changed", err)
	}
	if err := process.Wait(); err != nil || command.ProcessState.ExitCode() != 3 {
		t.Error(err, command.ProcessState)
	}
}

func TestWatchdogIsNotStartedWithoutItsOwner(t *testing.T) {
	refusal := errors.New("the owner is gone")
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	for _, ctx := range []context.Context{context.Background(), ended} {
		process, channel, err := startWatchdog(ctx, "/bin/sh", t.TempDir(), func() error { return refusal })
		var failure *processdomain.NativeFailure
		if process != nil || channel != nil || !errors.As(err, &failure) || failure.Unknown {
			t.Fatal(process, channel, err)
		}
	}
}

// Linux has no sandbox-exec, which is what the engine's order names. These
// tests put fencedCommand in its place: the same command behind the kernel
// fence of Linux. Everything else is the engine's own: selection, reservation,
// lease, order, start, program, decoder and result. The Linux product keeps
// the fence's own supervisor and takes no part of this.
const fencedMode = "fenced-command"

func init() {
	platformModes[fence.Command], platformModes[fencedMode] = fence.Run, fencedCommand
}

// fencedCommand runs one command in the fence and ends with its exit code.
func fencedCommand(arguments []string) int {
	const refused = 96
	root, scratch, command := arguments[0], arguments[1], arguments[2:]
	system, err := fence.Survey(context.Background())
	if err != nil || system.Tools[0].Path != command[0] {
		return refused
	}
	tree := func(path string, access fence.Access) fence.Tree {
		var status syscall.Stat_t
		_ = syscall.Lstat(path, &status) // The fence refuses what was not measured.
		return fence.Tree{Path: path, Device: uint64(status.Dev), Inode: status.Ino, Access: access}
	}
	directory, err := os.Getwd()
	if err != nil {
		return refused
	}
	input, err := io.ReadAll(os.Stdin)
	if err != nil {
		return refused
	}
	running, err := fence.Start(context.Background(), fence.Launch{Plan: fence.Plan{
		Executable: system.Tools[0], Arguments: command[1:], Environment: os.Environ(), Cwd: directory, System: system.Trees, Files: system.Files,
		Roots: []fence.Tree{tree(root, fence.Write)}, Scratch: tree(scratch, fence.Private), Budget: time.Minute,
	}, Input: input, Stdout: os.Stdout, Stderr: os.Stderr, Check: func() error { return nil }})
	if err != nil {
		return refused
	}
	if result, err := running.Wait(); err == nil && result.Code != nil && result.Drained && result.Clean {
		return *result.Code
	}
	return refused
}

// fencedHost is the engine's start of a watchdog with the one exchange above.
type fencedHost struct {
	command, root, scratch string
	engine                 ExecutablePin
}

func (h *fencedHost) Start(ctx context.Context, engine ExecutablePin, directory string, check func() error) (watchdogProcess, watchdogChannel, error) {
	h.engine = engine
	process, channel, err := startWatchdog(ctx, engine.Path, directory, check)
	if channel != nil {
		channel = &fencedChannel{channel, h}
	}
	return process, channel, err
}

type fencedChannel struct {
	watchdogChannel
	host *fencedHost
}

func (c *fencedChannel) Write(raw []byte) (int, error) {
	var order watchdogPrepare
	if json.Unmarshal(raw, &order) == nil && order.Type == "prepare" && order.Executable == seatbeltExecutable {
		at := slices.Index(order.Args, c.host.command)
		order.Executable, order.Args = c.host.engine.Path, append([]string{fencedMode, c.host.root, c.host.scratch}, order.Args[at:]...)
		changed, err := json.Marshal(order)
		if err != nil {
			return 0, err
		}
		if _, err := c.watchdogChannel.Write(append(changed, '\n')); err != nil {
			return 0, err
		}
		return len(raw), nil
	}
	return c.watchdogChannel.Write(raw)
}

// startFenced takes one command from its admission to its start.
func startFenced(t *testing.T, script string, input []byte) (*watchdogFixture, *processcontract.StartResponse, string) {
	t.Helper()
	if !fence.Supported || os.Geteuid() == 0 {
		t.Skip("NOT RUN: needs the fence of Linux, which refuses root")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	root, scratch, outside := filepath.Join(base, "work"), filepath.Join(base, "farol-shell-1"), filepath.Join(base, "outside")
	must(t, os.Mkdir(root, 0o700))
	must(t, os.Mkdir(scratch, 0o700))
	must(t, os.WriteFile(outside, []byte("untouched"), 0o600))
	system, err := fence.Survey(context.Background())
	must(t, err)

	selection, command := rootScopedFixture(t)
	command.Root, command.Cwd, command.Write = root, root, true
	command.RootIdentity, err = LiveRootIdentity(root)
	must(t, err)
	command.Executable, command.ExecutableSHA256 = system.Tools[0].Path, system.Tools[0].SHA256
	selection.Executables = []ExecutablePin{{command.Executable, command.ExecutableSHA256}}
	selection.Snapshot.Participant.Grant.Workspaces[0].Root = root
	selection.Snapshot.Approval.Workspaces[0].Root = root
	selection.Snapshot.Approval.Workspaces[0].RootIdentity = command.RootIdentity
	command.Environment = seatbeltEnvironment(selection, true)
	f := newWatchdogFixtureFor(t, selection, command, &confinementEvidenceDouble{})
	image := ownImage(t)
	host := &fencedHost{command: command.Executable, root: root, scratch: scratch}
	f.preparer.boundary.engine.Path, f.preparer.boundary.host = image, host

	invocation := sampleInvocation()
	invocation.Arguments, invocation.Input = []string{"--noprofile", "--norc", "-c", script, "bash", outside}, input
	_, err = f.route.Prepare(context.Background(), processcontract.PrepareRequest{OperationID: "operation", Invocation: invocation})
	must(t, err)
	f.preparer.selected.schedule = f.timers.schedule
	started, err := f.route.Start(context.Background(), processcontract.StartRequest{OperationID: "operation"})
	must(t, err)
	if host.engine.Path != image || f.reservation.calls != 1 {
		t.Fatal("not one reserved start of the engine's image", host.engine, f.reservation.calls)
	}
	t.Cleanup(func() {
		raw, err := os.ReadFile(outside)
		if err != nil || string(raw) != "untouched" {
			t.Errorf("the command left its fence: %q %v", raw, err)
		}
	})
	return f, started, root
}

func readFenced(t *testing.T, f *watchdogFixture, handle string) *processcontract.ReadResponse {
	t.Helper()
	out, err := f.route.Read(context.Background(), processcontract.ReadRequest{Handle: handle})
	must(t, err)
	return out
}

func settleFenced(t *testing.T, f *watchdogFixture) {
	t.Helper()
	select {
	case <-f.child().done:
	case <-time.After(anchorPatience):
		t.Fatal("the watchdog did not end")
	}
}

func TestWatchdogRunsAFencedCommandForTheEngine(t *testing.T) {
	input := bytes.Repeat([]byte{0, 255, '\n'}, 32*1024)
	f, started, root := startFenced(t, `cat > made
[ "$PWD" = "${1%/outside}/work" ] || exit 91
if cat "$1" 2>/dev/null; then exit 92; fi
if echo changed 2>/dev/null > "$1"; then exit 93; fi
printf out; printf err >&2; exit 7`, input)
	settleFenced(t, f)
	out := readFenced(t, f, started.Handle)
	if out.State != processcontract.Exited || out.ExitCode == nil || *out.ExitCode != 7 || out.StdoutBase64 != "b3V0" || out.StderrBase64 != "ZXJy" ||
		!out.RootWaited || !out.OutputDrained || out.GroupCleanup != processcontract.CleanupConfirmed || out.DescendantCleanup != processcontract.CleanupUnverified {
		t.Fatalf("%+v", out)
	}
	if made, err := os.ReadFile(filepath.Join(root, "made")); err != nil || !bytes.Equal(made, input) {
		t.Fatalf("%d of %d bytes: %v", len(made), len(input), err)
	}
	again, err := f.route.Start(context.Background(), processcontract.StartRequest{OperationID: "operation"})
	if err != nil || again.Handle != started.Handle || f.reservation.calls != 1 {
		t.Fatal("a second start", again, err)
	}
}

func TestWatchdogCancelsAFencedCommandForTheEngine(t *testing.T) {
	f, started, root := startFenced(t, "echo $$ > pid; sleep 600", nil)
	var pid int
	if !eventually(func() bool {
		raw, _ := os.ReadFile(filepath.Join(root, "pid"))
		var err error
		pid, err = strconv.Atoi(strings.TrimSpace(string(raw)))
		return err == nil
	}) {
		t.Fatal("the command did not start")
	}
	if _, err := f.route.Cancel(context.Background(), processcontract.CancelRequest{Handle: started.Handle}); err != nil {
		t.Fatal(err)
	}
	settleFenced(t, f)
	out := readFenced(t, f, started.Handle)
	if out.ExitCode != nil || out.ExitSignal != int(syscall.SIGKILL) || !out.RootWaited || !out.OutputDrained ||
		out.GroupCleanup != processcontract.CleanupConfirmed || out.DescendantCleanup != processcontract.CleanupUnverified {
		t.Fatalf("%+v", out)
	}
	// The command is no member of the watchdog's group on Linux: the fence's
	// supervisor ends it when the stopped process no longer holds it.
	if !eventually(func() bool { _, err := os.Stat("/proc/" + strconv.Itoa(pid)); return os.IsNotExist(err) }) {
		t.Fatal("the command outlived its cancel", pid)
	}
}

func TestWatchdogMissingProcess(t *testing.T) {
	for _, p := range []*nativeWatchdogProcess{nil, {}, {command: &exec.Cmd{}}} {
		var failure *processdomain.NativeFailure
		if p.killed() || !errors.As(p.Wait(), &failure) || !failure.Unknown {
			t.Fatal("missing handle reported a known exit")
		}
	}
}
