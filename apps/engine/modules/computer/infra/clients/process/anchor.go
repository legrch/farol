//go:build unix

package process

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

const (
	// watchdogDescriptor is the watchdog's end of the engine's socket pair.
	watchdogDescriptor = 3
	// The exit statuses. An accepted stop has none: it ends the watchdog too.
	watchdogUnused        = 0
	watchdogMisplaced     = 2
	watchdogSignalRefused = 84
	// watchdogGoesOn is no exit status: the watchdog has more to do.
	watchdogGoesOn = -1
)

// The closed diagnostics. No path, system message or environment leaves the
// watchdog.
const (
	watchdogInvalidPrepare  = "invalid-prepare"
	watchdogInvalidControl  = "invalid-control"
	watchdogInvalidStart    = "invalid-start"
	watchdogInvalidExit     = "invalid-exit"
	watchdogCommandError    = "command-error"
	watchdogStdinError      = "stdin-error"
	watchdogDispatchProblem = "dispatch-exception"
)

// watchdogEffects are the only signals a watchdog can send, how long it waits
// between the two that go to its group, and the clock on the wall.
type watchdogEffects struct {
	root  func(*os.Process) error
	group func(syscall.Signal) error
	grace time.Duration
	wall  func() time.Time
}

// watchdogWallPeriod is how often the clock on the wall is asked: timers stand
// still while the machine sleeps, that clock does not.
const watchdogWallPeriod = time.Second

// Watchdog is the whole program of the process that owns one confined command.
// It leads a process group of its own, which the command joins, and ends that
// group when the engine is gone: the engine's end of the channel closes with
// the engine, however abruptly it ends.
//
// One goroutine decides everything. It writes each message itself and waits for
// the engine to take it, so nothing queues up here: the command's pipes are not
// read meanwhile. The absolute deadline bounds every such wait.
func Watchdog(arguments []string) int {
	return runWatchdog(arguments, watchdogEffects{
		root:  (*os.Process).Kill,
		group: func(sent syscall.Signal) error { return syscall.Kill(-os.Getpid(), sent) },
		grace: 500 * time.Millisecond,
		wall:  time.Now,
	})
}

func runWatchdog(arguments []string, effects watchdogEffects) int {
	// Only a leader may end "its" group: anywhere else that group is the caller's.
	if len(arguments) != 0 || syscall.Getpgrp() != os.Getpid() {
		return watchdogMisplaced
	}
	channel := watchdogSocket()
	if channel == nil || !sealDescriptors() {
		return watchdogMisplaced
	}
	defer channel.Close()
	// Go raised its own limit of open files and would give the command the
	// engine's, which macOS keeps at 256. Setting it again passes the raised one
	// on, as the watchdog on Node did.
	var files syscall.Rlimit
	if syscall.Getrlimit(syscall.RLIMIT_NOFILE, &files) == nil {
		_ = syscall.Setrlimit(syscall.RLIMIT_NOFILE, &files)
	}
	a := &watchdogAnchor{
		channel:     channel,
		effects:     effects,
		orders:      make(chan []byte),
		output:      make(chan watchdogPart),
		exited:      make(chan *os.ProcessState),
		failed:      make(chan string),
		interrupted: make(chan struct{}),
		expired:     make(chan struct{}),
	}
	// Handlers, not an ignored disposition, which the command would inherit.
	signals := make(chan os.Signal, 4)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP, syscall.SIGQUIT)
	go a.interrupt(signals)
	go a.receive()
	return a.run()
}

// watchdogSocket is the channel to the engine, nil without one.
func watchdogSocket() *net.UnixConn {
	file := os.NewFile(watchdogDescriptor, "watchdog-channel")
	if file == nil {
		return nil
	}
	defer file.Close()
	connection, err := net.FileConn(file)
	if err != nil {
		return nil
	}
	channel, ok := connection.(*net.UnixConn)
	if !ok || channel.LocalAddr().Network() != "unix" {
		connection.Close()
		return nil
	}
	return channel
}

// sealDescriptors keeps from the command whatever this process was left with:
// the command gets three pipes and nothing else.
func sealDescriptors() bool {
	directory, err := os.Open("/dev/fd")
	if err != nil {
		return false
	}
	defer directory.Close()
	names, err := directory.Readdirnames(-1)
	if err != nil {
		return false
	}
	for _, name := range names {
		if descriptor, err := strconv.Atoi(name); err == nil && descriptor > 2 {
			syscall.CloseOnExec(descriptor)
		}
	}
	return true
}

// watchdogPart is one read of an output pipe, or the end of that pipe.
type watchdogPart struct {
	kind string
	data []byte
	err  error
}

type watchdogAnchor struct {
	channel *net.UnixConn
	effects watchdogEffects

	orders      chan []byte // Closed when the engine is gone.
	output      chan watchdogPart
	exited      chan *os.ProcessState
	failed      chan string
	interrupted chan struct{}
	expired     chan struct{} // Closed when either clock has passed the deadline.
	drained     <-chan time.Time

	writes sync.Mutex
	bound  time.Time // Of every write; it only ever moves closer.

	order     *watchdogOrder
	until     time.Time   // The order's deadline on the clock of the timers.
	root      *os.Process // The command, from its one start on.
	end       map[string]any
	pipes     int // Output pipes that somebody can still write to.
	written   int
	started   bool // Consumed before the start, whatever comes of it.
	stopping  bool
	closed    bool
	groupTold atomic.Bool // The group's one TERM; it reaches the watchdog too.
}

func (a *watchdogAnchor) run() int {
	for {
		status := watchdogGoesOn
		if a.closed {
			// A stop that crossed the close still gets its answer.
			select {
			case raw, open := <-a.orders:
				status = a.take(raw, open)
			default:
				return a.finish()
			}
		} else {
			select {
			case raw, open := <-a.orders:
				status = a.take(raw, open)
			case part := <-a.output:
				status = a.forward(part)
			case state := <-a.exited:
				status = a.settle(state)
			case reason := <-a.failed:
				status = a.refuse(reason)
			case <-a.expired:
				a.tell("deadline", nil)
				return a.finish()
			case <-a.drained:
				return a.finish()
			case <-a.interrupted:
				return a.finish()
			}
		}
		if status != watchdogGoesOn {
			return status
		}
	}
}

// receive hands over one line at a time. A line without its end is no order.
func (a *watchdogAnchor) receive() {
	defer close(a.orders)
	reader := bufio.NewReaderSize(a.channel, watchdogInputLimit)
	for {
		raw, err := reader.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			a.orders <- nil // Too long for any order, so an invalid one.
			return
		}
		if err != nil {
			return
		}
		a.orders <- bytes.Clone(raw)
	}
}

// interrupt ends the watchdog for a signal from outside, also while it waits for
// the engine to take a message.
func (a *watchdogAnchor) interrupt(signals <-chan os.Signal) {
	for range signals {
		if !a.groupTold.Load() {
			_ = a.limit(time.Unix(1, 0))
			a.interrupted <- struct{}{}
			return
		}
	}
}

// watch ends the wait for the deadline as soon as one of the two clocks has
// passed it, also while the watchdog waits for the engine to take a message. A
// clock that is set back changes nothing.
func (a *watchdogAnchor) watch(until, deadline time.Time) {
	timer, tick := time.NewTimer(time.Until(until)), time.NewTicker(watchdogWallPeriod)
	defer timer.Stop()
	defer tick.Stop()
	for over := false; !over; {
		select {
		case <-timer.C:
			over = true
		case <-tick.C:
			over = !a.effects.wall().Before(deadline)
		}
	}
	_ = a.limit(time.Unix(1, 0))
	close(a.expired)
}

func (a *watchdogAnchor) over() bool {
	return !time.Now().Before(a.until) || !a.effects.wall().Before(a.order.deadline)
}

// limit bounds the present write and every later one. The earliest bound stays,
// whichever goroutine set it.
func (a *watchdogAnchor) limit(bound time.Time) error {
	a.writes.Lock()
	defer a.writes.Unlock()
	if !a.bound.IsZero() && !bound.Before(a.bound) {
		return nil
	}
	a.bound = bound
	return a.channel.SetWriteDeadline(bound)
}

func (a *watchdogAnchor) take(raw []byte, open bool) int {
	if !open {
		return a.finish()
	}
	if isWatchdogPrepare(watchdogFields(raw)) {
		now := a.effects.wall()
		order, ok := parseWatchdogPrepare(raw, now)
		if !ok || a.order != nil {
			return a.refuse(watchdogInvalidPrepare)
		}
		a.order, a.until = &order, time.Now().Add(order.deadline.Sub(now))
		if a.limit(a.until) != nil {
			return a.finish()
		}
		go a.watch(a.until, order.deadline)
		return a.emit("prepared", nil)
	}
	control, ok := parseWatchdogControl(raw)
	if !ok || a.order == nil || control.ID != a.order.id {
		return a.refuse(watchdogInvalidControl)
	}
	switch {
	case control.Type == "stop" && a.stopping:
		return watchdogGoesOn
	case control.Type == "stop":
		a.stopping = true
		// The answer tells the intent only; the exit and the close tell the rest.
		if status := a.emit("stop-requested", nil); status != watchdogGoesOn {
			return status
		}
		return a.stop()
	case control.Type != "start" || a.started || a.stopping || a.over():
		return a.refuse(watchdogInvalidStart)
	}
	return a.start()
}

func (a *watchdogAnchor) start() int {
	a.started = true
	command := exec.Command(a.order.executable, a.order.arguments...)
	command.Dir = a.order.cwd
	// Never nil, which would mean this process's own environment.
	command.Env = make([]string, 0, len(a.order.variables))
	for name, value := range a.order.variables {
		command.Env = append(command.Env, name+"="+value)
	}
	slices.Sort(command.Env)
	var stdin io.WriteCloser
	var inputErr error
	if a.order.interactive {
		command.Stdin = os.Stdin
	} else {
		stdin, inputErr = command.StdinPipe()
	}
	stdout, outputErr := command.StdoutPipe()
	stderr, diagnosticErr := command.StderrPipe()
	if inputErr != nil || outputErr != nil || diagnosticErr != nil {
		return a.refuse(watchdogDispatchProblem)
	}
	if command.Start() != nil {
		return a.refuse(watchdogCommandError)
	}
	if a.order.interactive {
		os.Stdin.Close()
	}
	a.root, a.pipes = command.Process, 2
	if a.over() {
		return a.finish()
	}
	if status := a.emit("ready", nil); status != watchdogGoesOn {
		return status
	}
	go a.read("stdout", stdout)
	go a.read("stderr", stderr)
	if stdin != nil {
		go a.feed(stdin, a.order.stdin)
	}
	go func() {
		// The process and not the exec.Cmd, whose Wait closes the output pipes.
		state, _ := command.Process.Wait()
		a.exited <- state
	}()
	return watchdogGoesOn
}

func (a *watchdogAnchor) read(kind string, pipe io.Reader) {
	buffer := make([]byte, watchdogChunkLimit)
	for {
		n, err := pipe.Read(buffer)
		if n > 0 {
			a.output <- watchdogPart{
				kind: kind,
				data: bytes.Clone(buffer[:n]),
			}
		}
		if err != nil {
			a.output <- watchdogPart{
				kind: kind,
				err:  err,
			}
			return
		}
	}
}

// feed gives the command its input. A command may close it early (head, an
// argument error, a quick exit); that says nothing about its end.
func (a *watchdogAnchor) feed(pipe io.WriteCloser, input []byte) {
	_, err := pipe.Write(input)
	if closeErr := pipe.Close(); err == nil {
		err = closeErr
	}
	if err != nil && !errors.Is(err, syscall.EPIPE) {
		a.failed <- watchdogStdinError
	}
}

func (a *watchdogAnchor) forward(part watchdogPart) int {
	switch {
	case part.err == io.EOF:
		a.pipes--
		return a.close()
	case part.err != nil:
		return a.refuse(watchdogCommandError)
	}
	a.written += len(part.data)
	if !a.order.full && a.written > process.MaximumOutput {
		if status := a.emit("output-limit", nil); status != watchdogGoesOn {
			return status
		}
		return a.finish()
	}
	return a.emit(part.kind, map[string]any{"data": base64.StdEncoding.EncodeToString(part.data)})
}

// settle tells the command's own exit at once. Whoever still holds an output
// pipe is a member of the group that the command left behind, and is stopped.
func (a *watchdogAnchor) settle(state *os.ProcessState) int {
	status, ok := syscall.WaitStatus(0), false
	if state != nil {
		status, ok = state.Sys().(syscall.WaitStatus)
	}
	switch {
	case ok && status.Exited():
		a.end = map[string]any{
			"code":   status.ExitStatus(),
			"signal": nil,
		}
	case ok && status.Signaled():
		a.end = map[string]any{
			"code":   nil,
			"signal": int(status.Signal()),
		}
	default:
		return a.refuse(watchdogInvalidExit)
	}
	if status := a.emit("exit", a.end); status != watchdogGoesOn {
		return status
	}
	if a.pipes == 0 {
		return a.close()
	}
	return a.stopGroup()
}

// close follows the exit of the command and the end of both its output pipes.
// It says nothing about the command's descendants.
func (a *watchdogAnchor) close() int {
	if a.end == nil || a.pipes > 0 {
		return watchdogGoesOn
	}
	a.closed = true
	return a.emit("close", a.end)
}

// stop ends the command by its own handle and then asks its group.
func (a *watchdogAnchor) stop() int {
	if a.root == nil {
		return a.finish()
	}
	if a.closed {
		return watchdogGoesOn
	}
	if a.end == nil {
		// A command that has just ended needs no signal, which is no refusal.
		if err := a.effects.root(a.root); err != nil && !errors.Is(err, os.ErrProcessDone) {
			return a.refused()
		}
	}
	return a.stopGroup()
}

// stopGroup asks the group once. This living leader keeps the group's number, so
// the one KILL after the grace still names the same group. An engine that takes
// no message cannot prolong the grace.
func (a *watchdogAnchor) stopGroup() int {
	if a.groupTold.Swap(true) {
		return watchdogGoesOn
	}
	if a.effects.group(syscall.SIGTERM) != nil {
		return a.refused()
	}
	a.drained = time.After(a.effects.grace)
	if a.limit(time.Now().Add(a.effects.grace)) != nil {
		return a.finish()
	}
	return watchdogGoesOn
}

// finish ends the group, this process with it. It returns only when there never
// was a command, or when the signal was refused.
func (a *watchdogAnchor) finish() int {
	if a.root == nil {
		return watchdogUnused
	}
	if a.effects.group(syscall.SIGKILL) != nil {
		return a.refused()
	}
	for { // One's own end is not instant.
		time.Sleep(time.Second)
	}
}

// refused leaves the command as it is: its end is unknown and nothing signals it
// again. The exit status tells it when the message does not arrive.
func (a *watchdogAnchor) refused() int {
	a.tell("signal-refused", nil)
	return watchdogSignalRefused
}

func (a *watchdogAnchor) refuse(reason string) int {
	a.tell("error", map[string]any{"reason": reason})
	return a.finish()
}

// emit waits until the engine has room for one message. A message that did not
// go out whole is never sent again: the channel is lost.
func (a *watchdogAnchor) emit(kind string, fields map[string]any) int {
	if _, err := a.channel.Write(a.frame(kind, fields)); err != nil {
		return a.finish()
	}
	return watchdogGoesOn
}

// tell offers one last message and does not wait for room: what follows it, a
// stop or the watchdog's own end, must not depend on an engine that reads.
func (a *watchdogAnchor) tell(kind string, fields map[string]any) {
	frame := a.frame(kind, fields)
	_ = a.channel.SetWriteDeadline(time.Time{})
	if raw, err := a.channel.SyscallConn(); err == nil {
		_ = raw.Write(func(descriptor uintptr) bool {
			_, _ = syscall.Write(int(descriptor), frame)
			return true
		})
	}
}

func (a *watchdogAnchor) frame(kind string, fields map[string]any) []byte {
	message := map[string]any{
		"type": kind,
		"id":   nil,
	}
	if a.order != nil {
		message["id"] = a.order.id
	}
	for name, value := range fields {
		message[name] = value
	}
	// Strings, numbers and nulls only, so this cannot fail.
	raw, _ := json.Marshal(message)
	return append(raw, '\n')
}
