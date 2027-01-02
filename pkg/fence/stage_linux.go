package fence

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The stage's one extra descriptor: a socket to the supervisor. It answers with
// one of these bytes; the end of the stream after the go is the command itself.
const (
	stageSocket  = 3
	stageArmed   = 'A'
	stageRefused = 'R'
)

// steps are the calls that enforce the fence. Production has one set of them;
// the tests replace one at a time to prove that they notice.
type steps struct {
	version  func() int
	restrict func(rules int) error
	program  func(architecture string, signals bool) ([]instruction, error)
	become   func(image int, plan Plan) error
	sweep    func(unix.Signal, map[int]bool) bool
}

func enforced() steps {
	return steps{
		version:  landlockVersion,
		restrict: restrict,
		program:  program,
		become:   become,
		sweep:    sweep,
	}
}

// Run is the hidden mode of the binary. It returns only when it refused to run
// or the supervision ended; a stage that succeeds has become the command.
func Run(arguments []string) int {
	if len(arguments) != 1 {
		return 2
	}
	return run(enforced(), arguments[0], nil)
}

func run(s steps, mode string, extra []string) int {
	// Every restriction and the death signal belong to one thread.
	runtime.LockOSThread()
	if !fromEngine() {
		return 2
	}
	switch mode {
	case "supervise":
		return supervise(s, extra)
	case "stage":
		return stage(s)
	}
	return 2
}

// fromEngine reports that the parent runs this very image.
func fromEngine() bool {
	self, err := os.Stat("/proc/self/exe")
	if err != nil {
		return false
	}
	parent, err := os.Stat("/proc/" + strconv.Itoa(os.Getppid()) + "/exe")
	return err == nil && os.SameFile(self, parent)
}

func stage(s steps) int {
	debug.SetGCPercent(-1)
	var status unix.Stat_t
	if unix.Fstat(stageSocket, &status) != nil || status.Mode&unix.S_IFMT != unix.S_IFSOCK {
		return 2
	}
	unix.CloseOnExec(stageSocket)
	socket := os.NewFile(stageSocket, "stage")
	parent := os.Getppid()
	// The death signal is this thread's, which the command inherits.
	if unix.Prctl(unix.PR_SET_PDEATHSIG, uintptr(unix.SIGKILL), 0, 0, 0) != nil || os.Getppid() != parent {
		return 2
	}
	// The supervisor tells by this name whether an ended stage was the command.
	if os.WriteFile("/proc/self/comm", []byte(stageName), 0) != nil {
		return 2
	}
	var plan Plan
	if readFrame(socket, &plan) != nil {
		return 2
	}
	err := enter(s, plan, socket)
	if err == nil {
		return 2 // The supervisor or the engine is gone.
	}
	reason := byte(1)
	var refused *Refusal
	if errors.As(err, &refused) {
		for index, name := range reasons {
			if name == refused.Reason {
				reason = byte(index)
			}
		}
	}
	_, _ = socket.Write([]byte{stageRefused, reason})
	return 1
}

// enter does everything that can be refused, waits for the go and becomes the
// command. A nil error means that no go came.
func enter(s steps, plan Plan, socket *os.File) error {
	if os.Geteuid() == 0 || os.Geteuid() != os.Getuid() || os.Getegid() != os.Getgid() {
		// Root's capabilities reach around the rules of the files.
		return refuse(Confined)
	}
	if err := plan.check(); err != nil {
		return err
	}
	table, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil || nested(string(table), append([]Tree{plan.Scratch}, plan.Roots...)) {
		return refuse(Filesystem)
	}
	for _, shield := range plan.Shields {
		if !shielded(plan, shield) {
			return refuse(Confined)
		}
	}
	image, err := openPinned(plan.Executable)
	if err != nil {
		return err
	}
	r, err := rulesetFor(s.version())
	if err != nil {
		return err
	}
	filter, err := s.program(runtime.GOARCH, r.signals)
	if err != nil {
		return err
	}
	rules, err := createRuleset(r)
	if err != nil {
		return refuse(Confined)
	}
	cwd := -1
	for index, tree := range append([]Tree{plan.Scratch}, plan.Roots...) {
		directory, err := openTree(tree)
		if err != nil {
			return refuse(map[bool]string{
				true:  Directory,
				false: Workspace,
			}[index == 0])
		}
		if allow(rules, directory, treeRights(tree.Access)&r.files) != nil {
			return refuse(Confined)
		}
		if home, _ := plan.home(); home.Path == tree.Path && cwd < 0 {
			below, _ := filepath.Rel(tree.Path, plan.Cwd)
			cwd, err = unix.Openat2(directory, below, &unix.OpenHow{Flags: unix.O_PATH | unix.O_DIRECTORY | unix.O_CLOEXEC,
				Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS})
			if err != nil {
				return refuse(Cwd)
			}
		}
		unix.Close(directory)
	}
	for _, path := range plan.System {
		directory, err := openPlain(path, unix.O_PATH|unix.O_DIRECTORY)
		if err != nil {
			return refuse(Executable)
		}
		var status unix.Stat_t
		if unix.Fstat(directory, &status) != nil || status.Uid != 0 || status.Mode&0o022 != 0 {
			return refuse(Executable)
		}
		if allow(rules, directory, treeRights(Read)) != nil {
			return refuse(Confined)
		}
		unix.Close(directory)
	}
	for _, file := range plan.Files {
		target, err := openPlain(file.Path, unix.O_PATH)
		if err != nil {
			continue
		}
		var status unix.Stat_t
		kind := uint32(0)
		if unix.Fstat(target, &status) == nil {
			kind = status.Mode & unix.S_IFMT
		}
		if kind == unix.S_IFREG && !file.Write || kind == unix.S_IFCHR && status.Uid == 0 {
			if allow(rules, target, fileRights(file.Write)) != nil {
				return refuse(Confined)
			}
		}
		unix.Close(target)
	}
	if unix.Fchdir(cwd) != nil {
		return refuse(Cwd)
	}
	// A crash report would leave the approved directories, and a capability
	// the engine was given must not outlive the exec.
	if unix.Setrlimit(unix.RLIMIT_CORE, &unix.Rlimit{}) != nil ||
		unix.Prctl(unix.PR_CAP_AMBIENT, unix.PR_CAP_AMBIENT_CLEAR_ALL, 0, 0, 0) != nil ||
		unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0) != nil || s.restrict(rules) != nil {
		return refuse(Confined)
	}
	listener, err := install(filter)
	if err != nil {
		return refuse(Confined)
	}
	if unix.Sendmsg(stageSocket, []byte{stageArmed}, unix.UnixRights(listener), nil, 0) != nil {
		return refuse(Helper)
	}
	var answer [1]byte
	if _, err := io.ReadFull(socket, answer[:]); err != nil || answer[0] != controlGo {
		return nil
	}
	return s.become(image, plan)
}

// become replaces this process. Only the three streams stay open.
func become(image int, plan Plan) error {
	arguments, err := syscall.SlicePtrFromStrings(append([]string{plan.Executable.Path}, plan.Arguments...))
	if err != nil {
		return refuse(Admission)
	}
	environment, err := syscall.SlicePtrFromStrings(plan.Environment)
	if err != nil {
		return refuse(Admission)
	}
	if unix.CloseRange(3, math.MaxUint32, unix.CLOSE_RANGE_CLOEXEC) != nil {
		return refuse(Helper)
	}
	// A Go program raises its soft limit of open files and gives the original one
	// back only in syscall.Exec, which knows no descriptor. No program has an
	// empty name, so this call does that and nothing else.
	if syscall.Exec("", []string{""}, nil) != unix.ENOENT {
		return refuse(Helper)
	}
	var empty [1]byte
	_, _, _ = unix.Syscall6(unix.SYS_EXECVEAT, uintptr(image), uintptr(unsafe.Pointer(&empty[0])),
		uintptr(unsafe.Pointer(&arguments[0])), uintptr(unsafe.Pointer(&environment[0])), unix.AT_EMPTY_PATH, 0)
	runtime.KeepAlive(arguments)
	runtime.KeepAlive(environment)
	return refuse(Executable)
}

// openPlain opens a path none of whose parts is a link.
func openPlain(path string, flags uint64) (int, error) {
	for {
		fd, err := unix.Openat2(unix.AT_FDCWD, path, &unix.OpenHow{
			Flags:   flags | unix.O_CLOEXEC,
			Resolve: unix.RESOLVE_NO_SYMLINKS,
		})
		if err != unix.EINTR && err != unix.EAGAIN {
			return fd, err
		}
	}
}

// openTree opens an approved directory and refuses another object at its path.
func openTree(tree Tree) (int, error) {
	fd, err := openPlain(tree.Path, unix.O_PATH|unix.O_DIRECTORY)
	if err != nil {
		return -1, err
	}
	var status unix.Stat_t
	if err := unix.Fstat(fd, &status); err != nil || uint64(status.Dev) != tree.Device || status.Ino != tree.Inode || status.Uid != uint32(os.Getuid()) ||
		tree.Access == Private && status.Mode&0o7777 != 0o700 {
		unix.Close(fd)
		return -1, unix.ESTALE
	}
	return fd, nil
}

// openPinned opens the measured executable; the same descriptor is executed.
func openPinned(pin Pin) (int, error) {
	fd, err := openPlain(pin.Path, unix.O_RDONLY|unix.O_NONBLOCK)
	if err != nil {
		return -1, refuse(Executable)
	}
	digest, err := measured(fd)
	if err != nil || digest != pin.SHA256 {
		unix.Close(fd)
		return -1, refuse(Executable)
	}
	return fd, nil
}

// measured hashes a root-owned program nobody else may write.
func measured(fd int) (string, error) {
	var status unix.Stat_t
	if err := unix.Fstat(fd, &status); err != nil {
		return "", err
	}
	if status.Mode&unix.S_IFMT != unix.S_IFREG || status.Uid != 0 || status.Mode&0o022 != 0 || status.Mode&0o111 == 0 || status.Mode&(unix.S_ISUID|unix.S_ISGID) != 0 {
		return "", unix.EACCES
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, io.NewSectionReader(descriptor(fd), 0, status.Size)); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// descriptor reads a descriptor it does not own.
type descriptor int

func (d descriptor) ReadAt(data []byte, offset int64) (int, error) {
	n, err := unix.Pread(int(d), data, offset)
	if n < 0 {
		n = 0
	}
	if err == nil && n < len(data) {
		err = io.EOF
	}
	return n, err
}

// shielded compares objects, not names: a directory of the plan may be the
// shield, or hold it, under another name.
func shielded(plan Plan, shield Shield) bool {
	resolved, err := filepath.EvalSymlinks(shield.Path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return false
		}
		resolved = shield.Path
	}
	if !plan.clear(Shield{
		Path:      resolved,
		WriteOnly: shield.WriteOnly,
	}) {
		return false
	}
	for path := resolved; ; path = filepath.Dir(path) {
		var status unix.Stat_t
		switch err := unix.Stat(path, &status); err {
		case nil:
			for _, root := range plan.Roots {
				if uint64(status.Dev) == root.Device && status.Ino == root.Inode && (root.Access == Write || !shield.WriteOnly) {
					return false
				}
			}
		case unix.ENOENT:
		default:
			return false
		}
		if path == "/" {
			return true
		}
	}
}
