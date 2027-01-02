package engine

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The fault port of the engine's files is the kernel: the engine is started
// under a seccomp filter that hands its calls on files to the test, which lets
// each go on or fails one of them. The binary is the product's own, and nothing
// in it knows of the test.

// faultName is the name under which this test binary installs the filter and
// becomes the engine.
const faultName = "farol-faults"

func init() {
	if filepath.Base(os.Args[0]) == faultName {
		filtered()
	}
}

// filtered installs the filter on this thread, hands its descriptor to the test
// over descriptor 3 and executes the engine, which keeps the filter.
func filtered() {
	runtime.LockOSThread()
	err := func() error {
		if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
			return err
		}
		program := noticing(unix.SYS_OPENAT, unix.SYS_WRITE, unix.SYS_PWRITE64, unix.SYS_FSYNC, unix.SYS_FDATASYNC,
			unix.SYS_RENAMEAT, unix.SYS_RENAMEAT2, unix.SYS_UNLINKAT)
		table := unix.SockFprog{
			Len:    uint16(len(program)),
			Filter: &program[0],
		}
		// Killable waits only: a signal of the Go runtime would otherwise start
		// an interrupted call again, after it was already answered for.
		listener, _, errno := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER,
			unix.SECCOMP_FILTER_FLAG_NEW_LISTENER|unix.SECCOMP_FILTER_FLAG_WAIT_KILLABLE_RECV, uintptr(unsafe.Pointer(&table)))
		runtime.KeepAlive(program)
		if errno != 0 {
			return errno
		}
		if err := unix.Sendmsg(3, []byte{0}, unix.UnixRights(int(listener)), nil, 0); err != nil {
			return err
		}
		_, _ = unix.Close(int(listener)), unix.Close(3)
		return syscall.Exec(os.Args[1], os.Args[1:], os.Environ())
	}()
	fmt.Fprintln(os.Stderr, "faults:", err)
	os.Exit(126)
}

// noticing is the filter that notifies these calls and allows every other.
func noticing(calls ...uint32) []unix.SockFilter {
	program := []unix.SockFilter{{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS}}
	for i, call := range calls {
		program = append(program, unix.SockFilter{
			Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K,
			Jt:   uint8(len(calls) - i),
			K:    call,
		})
	}
	return append(program, unix.SockFilter{
		Code: unix.BPF_RET | unix.BPF_K,
		K:    unix.SECCOMP_RET_ALLOW,
	},
		unix.SockFilter{
			Code: unix.BPF_RET | unix.BPF_K,
			K:    unix.SECCOMP_RET_USER_NOTIF,
		})
}

// step is one call on a file: what it does, to which file below the fixture's
// root, and which of these it is.
type step struct {
	kind string
	file string
	nth  int
}

func (s step) String() string { return fmt.Sprintf("%s %s #%d", s.kind, s.file, s.nth) }

// failure is how a step fails. A lost answer is a call that was carried out and
// answered as failed.
type failure struct {
	name  string
	errno unix.Errno
	lost  bool
	// then, where it is set, runs while the step waits; without an errno the step
	// is not failed.
	then func(thread int)
}

var (
	noSpace = failure{
		name:  "ENOSPC",
		errno: unix.ENOSPC,
	}
	ioError = failure{
		name:  "EIO",
		errno: unix.EIO,
	}
	denied = failure{
		name:  "EACCES",
		errno: unix.EACCES,
	}
	lost = failure{
		name:  "lost",
		errno: unix.EIO,
		lost:  true,
	}
)

// disk is the fault port over the engines of one fixture. While it is armed it
// records the steps below the engine's own directories and fails one of them,
// once.
type disk struct {
	root string
	// program is the engine's binary.
	program os.FileInfo
	mu      sync.Mutex
	armed   bool
	seen    map[string]int
	order   []step
	fail    *step
	how     failure
	fired   bool
	// hung is a step that waits, beside the one to fail, until freed is closed.
	hung  *step
	freed chan struct{}
	// slow is how long each call of a slow volume takes. An engine that left may
	// still be served when it changes.
	slow atomic.Int64
	// served ends once no process of the engines holds the filter any more.
	served sync.WaitGroup
}

func newDisk(t *testing.T, fx *fixture) *disk {
	t.Helper()
	program, err := os.Stat(binary)
	must(t, err)
	d := &disk{
		root:    fx.root,
		program: program,
	}
	fx.wrap = d.wrap
	return d
}

// arm starts the recording, with the one step to fail where one is given.
func (d *disk) arm(fail *step, how failure) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.armed, d.seen, d.order, d.fail, d.how, d.fired = true, map[string]int{}, nil, fail, how, false
}

// hang has that step of an armed disk wait until it is freed, at the latest as the
// test ends. It is then carried out, and every other step goes on meanwhile.
func (d *disk) hang(t *testing.T, at step) (free func()) {
	t.Helper()
	freed := make(chan struct{})
	free = sync.OnceFunc(func() { close(freed) })
	t.Cleanup(free)
	d.mu.Lock()
	defer d.mu.Unlock()
	d.hung, d.freed = &at, freed
	return free
}

// disarm ends it: the steps in the order they came, and whether the one to fail
// was among them.
func (d *disk) disarm() ([]step, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.armed = false
	return d.order, d.fired
}

// wrap starts the engine under the filter.
func (d *disk) wrap(t *testing.T, command *exec.Cmd) func() {
	t.Helper()
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	must(t, err)
	theirs := os.NewFile(uintptr(pair[1]), "faults")
	self, err := os.Executable()
	must(t, err)
	command.Args = append([]string{faultName, command.Path}, command.Args[1:]...)
	command.Path, command.ExtraFiles = self, []*os.File{theirs}
	return func() {
		t.Helper()
		defer unix.Close(pair[0])
		must(t, theirs.Close())
		listener, err := received(pair[0])
		if err != nil {
			t.Fatal("no filter for the engine: ", err)
		}
		d.served.Go(func() { d.serve(listener) })
	}
}

// received takes the one descriptor sent over the socket.
func received(socket int) (int, error) {
	wait := unix.Timeval{Sec: 20}
	if err := unix.SetsockoptTimeval(socket, unix.SOL_SOCKET, unix.SO_RCVTIMEO, &wait); err != nil {
		return -1, err
	}
	control := make([]byte, unix.CmsgSpace(4))
	var n int
	var err error
	// A signal of the runtime ends a receive that has a time limit.
	for err = unix.EINTR; err == unix.EINTR; {
		_, n, _, _, err = unix.Recvmsg(socket, make([]byte, 1), control, unix.MSG_CMSG_CLOEXEC)
	}
	if err != nil {
		return -1, err
	}
	messages, err := unix.ParseSocketControlMessage(control[:n])
	if err != nil || len(messages) != 1 {
		return -1, errors.Join(errors.New("no descriptor"), err)
	}
	descriptors, err := unix.ParseUnixRights(&messages[0])
	if err != nil || len(descriptors) != 1 {
		return -1, errors.Join(errors.New("no descriptor"), err)
	}
	return descriptors[0], nil
}

// notice is struct seccomp_notif and verdict is struct seccomp_notif_resp.
type notice struct {
	ID           uint64
	Process      uint32
	Flags        uint32
	Call         int32
	Architecture uint32
	Pointer      uint64
	Arguments    [6]uint64
}

type verdict struct {
	ID    uint64
	Value int64
	Error int32
	Flags uint32
}

// serve answers until no process holds the filter any more.
func (d *disk) serve(listener int) {
	defer unix.Close(listener)
	var hanging sync.WaitGroup
	defer hanging.Wait()
	control := func(request uintptr, argument unsafe.Pointer) unix.Errno {
		_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(listener), request, uintptr(argument))
		return errno
	}
	for {
		ready := []unix.PollFd{{Fd: int32(listener), Events: unix.POLLIN}}
		if _, err := unix.Poll(ready, -1); err != nil && err != unix.EINTR {
			return
		}
		if ready[0].Revents&unix.POLLIN == 0 {
			// The kernel answers POLLERR where a signal met its lock: only a
			// hang-up says that no process holds the filter. A listener closed
			// before that fails every later call of the engine with ENOSYS.
			if ready[0].Revents&(unix.POLLHUP|unix.POLLNVAL) != 0 {
				return
			}
			continue
		}
		var n notice
		if control(unix.SECCOMP_IOCTL_NOTIF_RECV, unsafe.Pointer(&n)) != 0 {
			continue // The caller died.
		}
		reply := verdict{
			ID:    n.ID,
			Flags: unix.SECCOMP_USER_NOTIF_FLAG_CONTINUE,
		}
		errno, freed := d.due(n)
		if errno != 0 {
			reply = verdict{
				ID:    n.ID,
				Error: -int32(errno),
			}
		}
		send := func() {
			// A signal that met the lock left the caller unanswered.
			for control(unix.SECCOMP_IOCTL_NOTIF_SEND, unsafe.Pointer(&reply)) == unix.EINTR {
			}
		}
		if freed != nil {
			hanging.Go(func() { <-freed; send() })
			continue
		}
		time.Sleep(time.Duration(d.slow.Load()))
		send()
	}
}

// heldMark is the mark of access that was taken away and may not be saved.
const heldMark = "state/resume-held"

// varying are the parts of a file's name that differ between runs.
var varying = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}|host-[0-9a-z]+|[0-9a-f]{12,}|[0-9]{4,}`)

// trapped is one notified call of a thread that waits in it.
type trapped struct {
	notice
	thread string
}

func (c trapped) descriptor(at int) string {
	return "/proc/" + c.thread + "/fd/" + strconv.Itoa(int(int32(c.Arguments[at])))
}

// named is the file of a path argument, below its directory argument.
func (c trapped) named(directory, path int) string {
	name := c.text(c.Arguments[path])
	if filepath.IsAbs(name) {
		return filepath.Clean(name)
	}
	link := "/proc/" + c.thread + "/cwd"
	if int32(c.Arguments[directory]) != unix.AT_FDCWD {
		link = c.descriptor(directory)
	}
	base, _ := os.Readlink(link)
	return filepath.Join(base, name)
}

func (c trapped) memory(address uint64, size int) []byte {
	file, err := os.Open("/proc/" + c.thread + "/mem")
	if err != nil {
		return nil
	}
	defer file.Close()
	data := make([]byte, size)
	n, _ := file.ReadAt(data, int64(address))
	return data[:n]
}

func (c trapped) text(address uint64) string {
	data := c.memory(address, unix.PathMax)
	if end := bytes.IndexByte(data, 0); end >= 0 {
		return string(data[:end])
	}
	return string(data)
}

// what is the step a call makes and the file it makes it on.
func (c trapped) what() (kind, file string) {
	switch uintptr(c.Call) {
	case unix.SYS_OPENAT:
		kind = "open"
		if int(c.Arguments[2])&unix.O_CREAT != 0 {
			kind = "create"
		}
		return kind, c.named(0, 1)
	case unix.SYS_WRITE, unix.SYS_PWRITE64:
		file, _ = os.Readlink(c.descriptor(0))
		return "write", file
	case unix.SYS_FSYNC, unix.SYS_FDATASYNC:
		file, _ = os.Readlink(c.descriptor(0))
		if info, err := os.Stat(c.descriptor(0)); err == nil && info.IsDir() {
			return "dirsync", file
		}
		return "sync", file
	case unix.SYS_UNLINKAT:
		return "remove", c.named(0, 1)
	}
	return "rename", c.named(2, 3)
}

// codexWork is the folder that a check of a Codex works below.
const codexWork = "state/codex-host-probe"

// own is the file's name below the fixture's root where it is one of the
// engine's: its state, its profile and the folder of the connector's key.
func (d *disk) own(file string) (string, bool) {
	relative, err := filepath.Rel(d.root, strings.TrimSuffix(file, " (deleted)"))
	if err != nil {
		return "", false
	}
	if first, _, _ := strings.Cut(relative, string(filepath.Separator)); first != "state" && first != "farol-private" {
		return "", false
	}
	// What a check of a Codex works with is gone after it, and holds nothing of the
	// change.
	if relative == codexWork || strings.HasPrefix(relative, codexWork+string(filepath.Separator)) {
		return "", false
	}
	return varying.ReplaceAllString(relative, "*"), true
}

// due records the call and answers the error it is to fail with, or nothing.
// A call that is to hang answers what it waits for.
func (d *disk) due(n notice) (unix.Errno, <-chan struct{}) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.armed {
		return 0, nil
	}
	c := trapped{
		notice: n,
		thread: strconv.Itoa(int(n.Process)),
	}
	// The processes the engine starts keep the filter and are left alone.
	if program, err := os.Stat("/proc/" + c.thread + "/exe"); err != nil || !os.SameFile(program, d.program) {
		return 0, nil
	}
	kind, file := c.what()
	name, own := d.own(file)
	// Of the removals only that of the mark is a step: the others are not faulted.
	if !own || kind == "remove" && name != heldMark {
		return 0, nil
	}
	d.seen[kind+" "+name]++
	at := step{kind, name, d.seen[kind+" "+name]}
	d.order = append(d.order, at)
	if d.hung != nil && *d.hung == at {
		d.hung = nil
		return 0, d.freed
	}
	if d.fail == nil || d.fired || *d.fail != at {
		return 0, nil
	}
	d.fired = true
	if d.how.then != nil {
		d.how.then(int(n.Process))
		return d.how.errno, nil
	}
	if d.how.lost {
		if err := c.carryOut(); err != nil {
			fmt.Fprintln(os.Stderr, "faults: the call was not carried out:", at, err)
		}
	}
	return d.how.errno, nil
}

// carryOut does for the waiting thread what it asked.
func (c trapped) carryOut() error {
	switch uintptr(c.Call) {
	case unix.SYS_OPENAT:
		fd, err := unix.Open(c.named(0, 1), int(c.Arguments[2])|unix.O_CLOEXEC, uint32(c.Arguments[3]))
		if err != nil {
			return err
		}
		return unix.Close(fd)
	case unix.SYS_WRITE, unix.SYS_PWRITE64:
		info, err := os.ReadFile("/proc/" + c.thread + "/fdinfo/" + strconv.Itoa(int(int32(c.Arguments[0]))))
		if err != nil {
			return err
		}
		var at, flags int64
		for line := range strings.Lines(string(info)) {
			if value, is := strings.CutPrefix(line, "pos:"); is {
				at, _ = strconv.ParseInt(strings.TrimSpace(value), 10, 64)
			}
			if value, is := strings.CutPrefix(line, "flags:"); is {
				flags, _ = strconv.ParseInt(strings.TrimSpace(value), 8, 64)
			}
		}
		if uintptr(c.Call) == unix.SYS_PWRITE64 {
			at = int64(c.Arguments[3])
		}
		fd, err := unix.Open(c.descriptor(0), unix.O_WRONLY|unix.O_CLOEXEC|int(flags)&unix.O_APPEND, 0)
		if err != nil {
			return err
		}
		_, err = unix.Pwrite(fd, c.memory(c.Arguments[1], int(c.Arguments[2])), at)
		return errors.Join(err, unix.Close(fd))
	case unix.SYS_FSYNC, unix.SYS_FDATASYNC:
		fd, err := unix.Open(c.descriptor(0), unix.O_RDONLY|unix.O_CLOEXEC, 0)
		if err != nil {
			return err
		}
		return errors.Join(unix.Fsync(fd), unix.Close(fd))
	case unix.SYS_UNLINKAT:
		return unix.Unlinkat(unix.AT_FDCWD, c.named(0, 1), int(c.Arguments[2]))
	}
	var flags uint
	if uintptr(c.Call) == unix.SYS_RENAMEAT2 {
		flags = uint(c.Arguments[4])
	}
	return unix.Renameat2(unix.AT_FDCWD, c.named(0, 1), unix.AT_FDCWD, c.named(2, 3), flags)
}
