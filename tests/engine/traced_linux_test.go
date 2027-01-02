//go:build linux && amd64

package engine

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// tracing runs one engine under trace for its whole life. Once armed it lists
// the changes the engine makes below the fixture's state that a kill can tell
// apart, and kills it before the nth of them.
type tracing struct {
	root string

	mutex sync.Mutex
	armed bool
	nth   int
	made  []string
}

// arm begins the count: the engine dies before its nth change from here on, or
// with nth 0 runs on.
func (w *tracing) arm(nth int) {
	w.mutex.Lock()
	defer w.mutex.Unlock()
	w.armed, w.nth, w.made = true, nth, nil
}

// disarm ends the count and answers the changes that were made.
func (w *tracing) disarm() []string {
	w.mutex.Lock()
	defer w.mutex.Unlock()
	w.armed = false
	return w.made
}

// changes takes one change a thread is about to make and says whether the
// engine dies before it.
func (w *tracing) changes(tid int, registers *unix.PtraceRegs) bool {
	w.mutex.Lock()
	defer w.mutex.Unlock()
	if !w.armed {
		return false
	}
	what, ok := change(tid, registers, w.root)
	if !ok || !telling(what) {
		return false
	}
	if len(w.made)+1 == w.nth {
		w.armed = false
		w.made = append(w.made, what)
		return true
	}
	w.made = append(w.made, what)
	return false
}

// telling leaves out the changes whose kill the next one's already is, which
// keeps the table within a test's time: making a file that a rename publishes
// later, a first write's apart, whose bytes outlive it; and the log of
// operations, which is neither the Access Store nor a lifecycle file.
func telling(what string) bool {
	if strings.Contains(what, "/operations") {
		return false
	}
	private := strings.Contains(what, ".tmp") || strings.Contains(what, "/.writing-")
	return !private || strings.Contains(what, "-first.tmp") || !strings.HasPrefix(what, "create ") && !strings.HasPrefix(what, "write ")
}

// starts is the fixture's starter: it starts the engine under trace.
func (w *tracing) starts(t *testing.T, e *engine) {
	t.Helper()
	// A file, as nothing here waits for the command and so for a copy of a pipe.
	said, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
	must(t, err)
	kept := e.command.Stderr
	e.command.Stderr = said
	e.command.SysProcAttr = &syscall.SysProcAttr{
		Ptrace:  true,
		Setpgid: true,
	}
	started := make(chan error, 1)
	go func() {
		// Only the thread that started a traced process may drive it. It stays
		// locked, and so ends with this goroutine.
		runtime.LockOSThread()
		if err := e.command.Start(); err != nil {
			started <- err
			return
		}
		pid := e.command.Process.Pid
		var status unix.WaitStatus
		_, err := unix.Wait4(pid, &status, 0, nil)
		if err == nil {
			// Its threads are traced, the processes it starts are not.
			err = unix.PtraceSetOptions(pid, unix.PTRACE_O_TRACECLONE|unix.PTRACE_O_TRACESYSGOOD|unix.PTRACE_O_EXITKILL)
		}
		if err == nil {
			err = unix.PtraceSyscall(pid, 0)
		}
		started <- err
		if err != nil {
			_ = unix.Kill(pid, unix.SIGKILL)
		}
		e.exit = w.drive(pid)
		if raw, err := os.ReadFile(said.Name()); err == nil {
			_, _ = io.WriteString(kept, string(raw))
		}
		_ = said.Close()
		close(e.exited)
	}()
	must(t, <-started)
}

// drive resumes the engine from stop to stop until it left.
func (w *tracing) drive(pid int) error {
	seen, inside := map[int]bool{pid: true}, map[int]bool{}
	for {
		var status unix.WaitStatus
		tid, err := unix.Wait4(-pid, &status, unix.WALL, nil)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return err
		}
		if !status.Stopped() {
			// The first thread is reported last.
			if tid != pid {
				continue
			}
			if status.Exited() && status.ExitStatus() == 0 {
				return nil
			}
			return fmt.Errorf("exit %d, signal %v", status.ExitStatus(), status.Signal())
		}
		deliver := 0
		switch signal := status.StopSignal(); {
		case signal == unix.SIGTRAP|0x80:
			inside[tid] = !inside[tid]
			var registers unix.PtraceRegs
			if inside[tid] && unix.PtraceGetRegs(tid, &registers) == nil && w.changes(tid, &registers) {
				_ = unix.Kill(pid, unix.SIGKILL)
			}
		case signal == unix.SIGTRAP && status.TrapCause() > 0:
		case signal == unix.SIGSTOP && !seen[tid]:
		default:
			deliver = int(signal)
		}
		seen[tid] = true
		_ = unix.PtraceSyscall(tid, deliver)
	}
}
