package fence

import (
	"io"
	"os"
	"os/signal"
	"runtime"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// The supervisor's extra descriptors, all pipes of the engine.
const (
	superviseControl = 3 + iota
	superviseReport
	superviseInput
	superviseOutput
	superviseDiagnostic
	superviseEnd
)

// supervise starts the stage, carries out the notified metadata changes and
// owns every process of the command until none is left. It holds no authority:
// the engine decides the go and the stop, and its end is a stop.
func supervise(s steps, extra []string) int {
	for fd := superviseControl; fd < superviseEnd; fd++ {
		var status unix.Stat_t
		if unix.Fstat(fd, &status) != nil || status.Mode&unix.S_IFMT != unix.S_IFIFO {
			return 2
		}
		unix.CloseOnExec(fd)
	}
	// Received and dropped: only the engine ends this process.
	dropped := make(chan os.Signal, 1)
	signal.Notify(dropped, unix.SIGTERM, unix.SIGINT, unix.SIGHUP)
	reaped := make(chan os.Signal, 1)
	signal.Notify(reaped, unix.SIGCHLD)
	control, out := os.NewFile(superviseControl, "control"), os.NewFile(superviseReport, "report")
	send := func(r report) { _ = writeFrame(out, r) }
	refused := func(reason string) int {
		send(report{
			State:  reportRefused,
			Reason: reason,
		})
		return 1
	}
	lost := func() int { send(report{State: reportLost}); return 1 }

	var plan Plan
	if readFrame(control, &plan) != nil || plan.check() != nil {
		return refused(Admission)
	}
	if unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0) != nil {
		return refused(Helper)
	}
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return refused(Helper)
	}
	for fd := superviseInput; fd < superviseEnd; fd++ {
		if unix.SetNonblock(fd, false) != nil {
			return refused(Helper)
		}
	}
	root, err := syscall.ForkExec("/proc/self/exe", append([]string{"farol", Command, "stage"}, extra...), &syscall.ProcAttr{
		Dir:   "/",
		Env:   []string{},
		Files: []uintptr{superviseInput, superviseOutput, superviseDiagnostic, uintptr(pair[1])},
		Sys: &syscall.SysProcAttr{
			Setsid:    true,
			Pdeathsig: unix.SIGKILL,
		},
	})
	if err != nil {
		return refused(Helper)
	}
	for _, fd := range []int{superviseInput, superviseOutput, superviseDiagnostic, pair[1]} {
		unix.Close(fd)
	}
	stage := os.NewFile(uintptr(pair[0]), "stage")
	// Until the go nothing of the command has run, so its end needs no grace.
	end := func() {
		_ = unix.Kill(root, unix.SIGKILL)
		for {
			if _, err := unix.Wait4(root, nil, 0, nil); err != unix.EINTR {
				return
			}
		}
	}
	if writeFrame(stage, plan) != nil {
		end()
		return lost()
	}
	kind, reason, listener := hear(pair[0])
	switch {
	case kind == stageRefused:
		end()
		return refused(reason)
	case kind != stageArmed || listener < 0:
		end()
		return lost()
	}
	broker, err := newBroker(plan, listener)
	if err != nil {
		end()
		return refused(Directory)
	}
	go broker.serve()
	send(report{State: reportArmed})
	var order [1]byte
	if _, err := io.ReadFull(control, order[:]); err != nil || order[0] != controlGo {
		end()
		return 1
	}
	if _, err := stage.Write(order[:]); err != nil {
		end()
		return lost()
	}
	kind, reason, _ = hear(pair[0])
	runtime.KeepAlive(stage) // Its finalizer would close the socket under hear.
	if kind == stageRefused {
		end()
		return refused(reason)
	}
	// The end of the stream is the command, or a stage that died before it.
	var t tree
	if kind == 0 && became(root) {
		send(report{State: reportStarted})
	} else {
		send(report{State: reportLost})
		// Whatever there is ends, and no end of it is told as the command's.
		t.exited = true
	}
	return watch(s, t, root, plan.Budget, control, reaped, send)
}

// watch is the command's lifetime. Children are reaped and signalled in this
// one loop, so a number it signals still names the child it saw.
func watch(s steps, t tree, root int, budget time.Duration, control io.Reader, reaped <-chan os.Signal, send func(report)) int {
	orders := make(chan byte)
	go func() {
		defer close(orders)
		var order [1]byte
		for {
			if _, err := io.ReadFull(control, order[:]); err != nil {
				return
			}
			orders <- order[0]
		}
	}()
	deadline := time.After(budget)
	// asked and killed are the children that have the one or the other signal.
	asked, killed := map[int]bool{}, map[int]bool{}
	// over asks for the end of the command, ordered also for an answer. Both wait
	// for the reaping, which tells whether the command has ended by itself.
	over, ordered := false, false
	for {
		empty, moved := false, false
		for {
			var status unix.WaitStatus
			pid, err := unix.Wait4(-1, &status, unix.WNOHANG|unix.WALL, nil)
			if err == unix.EINTR {
				continue
			}
			empty = err == unix.ECHILD
			if err != nil || pid == 0 {
				break
			}
			delete(asked, pid)
			delete(killed, pid)
			if pid == root && !t.exited {
				t.end()
				r := report{State: reportExited}
				if status.Signaled() {
					r.Signal = int(status.Signal())
				} else {
					code := status.ExitStatus()
					r.Code = &code
				}
				send(r)
			}
		}
		if over {
			if t.stop(time.Now()) && ordered {
				send(report{State: reportStopping})
			}
			over, ordered = false, false
		}
		switch t.next(time.Now(), empty) {
		case clean:
			if !t.told {
				send(report{
					State: reportSettled,
					Clean: true,
					Left:  t.left,
				})
			}
			return 0
		case abandoned:
			// The engine stops waiting. This process stays: it is the only one
			// that can still end them.
			send(report{State: reportSettled})
			moved = true
		case terminate:
			if t.exited {
				s.sweep(unix.SIGTERM, asked)
			} else {
				// The unreaped leader keeps the number of its own group.
				_ = unix.Kill(-root, unix.SIGTERM)
			}
		case kill:
			moved = s.sweep(unix.SIGKILL, killed)
		}
		if moved {
			continue // A tree that still changes gets no time to grow.
		}
		pause := 100 * time.Millisecond
		if t.stopping && !t.told {
			pause = 5 * time.Millisecond
		}
		select {
		case <-reaped:
		case order, open := <-orders:
			over = true
			if !open {
				orders = nil // The engine is gone.
			} else {
				ordered = order == controlStop
			}
		case <-deadline:
			over = true
		case <-time.After(pause):
		}
	}
}

// hear reads one answer of the stage. The end of the stream answers zero.
func hear(socket int) (kind byte, reason string, listener int) {
	data, rights := make([]byte, 2), make([]byte, unix.CmsgSpace(4))
	var n, size int
	var err error
	for {
		n, size, _, _, err = unix.Recvmsg(socket, data, rights, unix.MSG_CMSG_CLOEXEC)
		if err != unix.EINTR {
			break
		}
	}
	listener = -1
	if err != nil || n < 1 {
		return 0, "", listener
	}
	if messages, err := unix.ParseSocketControlMessage(rights[:size]); err == nil && len(messages) == 1 {
		if descriptors, err := unix.ParseUnixRights(&messages[0]); err == nil && len(descriptors) == 1 {
			listener = descriptors[0]
		}
	}
	reason = Confined
	if n == 2 && int(data[1]) < len(reasons) {
		reason = reasons[data[1]]
	}
	return data[0], reason, listener
}
