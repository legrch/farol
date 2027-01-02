package fence

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// These tests run real commands behind the real fence. Each rule has a test
// that also runs with that one rule taken out of the test's own copy of the
// steps, to prove that the test would notice.
func TestMain(m *testing.M) {
	if len(os.Args) > 2 && os.Args[1] == Command {
		os.Exit(run(broken(os.Args[3:]), os.Args[2], os.Args[3:]))
	}
	// The copy that withProbe makes is only ever the probe. It must not become
	// the whole suite again, inside the fence, when a script calls it wrongly.
	if filepath.Base(os.Args[0]) == "probe" {
		os.Exit(probe(os.Args[1:]))
	}
	if len(os.Args) > 2 && os.Args[1] == "engine" {
		os.Exit(engine(os.Args[2], os.Args[3:]))
	}
	os.Exit(m.Run())
}

const (
	oldKernel = "old-kernel"
	minimum   = "minimum"
	noFiles   = "no-files"
	noFilter  = "no-filter"
	noSweep   = "no-sweep"
	listeners = "listeners"
	lateSweep = "late-sweep"
	slowSweep = "slow-sweep"
	lostStage = "lost-stage"
)

// broken takes the named rules out.
func broken(names []string) steps {
	s := enforced()
	for _, name := range names {
		switch name {
		case oldKernel:
			s.version = func() int { return minimumLandlock - 1 }
		case minimum:
			s.version = func() int { return minimumLandlock }
		case noFiles:
			s.restrict = func(int) error { return nil }
		case noFilter:
			s.program = func(string, bool) ([]instruction, error) { return []instruction{answer(actionAllow)}, nil }
		case listeners:
			s.program = func(architecture string, signals bool) ([]instruction, error) {
				filter, err := program(architecture, signals)
				m, _ := machineFor(architecture)
				for index := 0; index+1 < len(filter); index++ {
					head := filter[index].Code == bpfEqual && filter[index+1] == argument(1)
					if head && (filter[index].K == m.calls["seccomp"] || filter[index].K == m.calls["ioctl"]) {
						filter[index].K = lastCall // No rule for the call any more.
					}
				}
				return filter, err
			}
		case lateSweep, slowSweep:
			after := patience + time.Second
			if name == slowSweep {
				after = 2 * time.Second
			}
			var first time.Time
			sweep := s.sweep
			s.sweep = func(signal unix.Signal, done map[int]bool) bool {
				if first.IsZero() {
					first = time.Now()
				}
				return time.Since(first) > after && sweep(signal, done)
			}
		case lostStage:
			s.become = func(int, Plan) error { return unix.Kill(os.Getpid(), unix.SIGKILL) }
		case noSweep:
			s.sweep = func(unix.Signal, map[int]bool) bool { return false }
		}
	}
	return s
}

// probe is a command that asks the kernel directly.
func probe(arguments []string) int {
	if len(arguments) < 2 {
		return 2
	}
	call, arguments := arguments[0], arguments[1:]
	number := func(index int) int { var n int; _, _ = fmt.Sscan(arguments[index], &n); return n }
	var err error
	switch call {
	case "socket":
		_, err = unix.Socket(number(0), number(1), 0)
	case "socketpair":
		_, err = unix.Socketpair(unix.AF_UNIX, number(0), 0)
	case "kill":
		err = unix.Kill(number(0), 0)
	case "ring":
		_, _, errno := unix.Syscall(unix.SYS_IO_URING_SETUP, 1, 0, 0)
		if err = errno; errno == 0 {
			err = nil
		}
	case "unshare":
		err = unix.Unshare(unix.CLONE_NEWUSER)
	case "ptrace":
		err = unix.PtraceAttach(number(0))
	case "watch":
		var fd int
		if fd, err = unix.InotifyInit1(0); err == nil {
			_, err = unix.InotifyAddWatch(fd, arguments[0], unix.IN_CREATE)
		}
	case "ioctl":
		_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(number(0)), uintptr(number(1)), 0)
		if err = errno; errno == 0 {
			err = nil
		}
	case "verity":
		err = sealed(arguments[0])
	case "sigio":
		err = signalled(number(0), number(1))
	case "read-attribute":
		_, err = unix.Lgetxattr(arguments[0], "user.farol", make([]byte, 100))
	case "list-attributes":
		_, err = unix.Listxattr(arguments[0], make([]byte, 100))
	case "attribute":
		err = unix.Setxattr(arguments[0], "user.farol", []byte("x"), 0)
	case "filter":
		// A filter of its own that may only take away.
		if err = unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err == nil {
			err = ownFilter(0, []instruction{answer(actionAllow)})
		}
	case "listener":
		err = aroundTheSupervisor(arguments[0])
	case "descriptors":
		// What this program opened itself is marked to close; the rest it got.
		for fd := 3; fd < 1024 && err == nil; fd++ {
			if flags, failed := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0); failed == nil && flags&unix.FD_CLOEXEC == 0 {
				err = fmt.Errorf("inherited descriptor %d", fd)
			}
		}
	case "chmod-read-only":
		// A descriptor that is only open for reading still names its file.
		var fd int
		if fd, err = unix.Open(arguments[0], unix.O_RDONLY, 0); err == nil {
			err = unix.Fchmod(fd, 0o777)
		}
	default:
		return 2
	}
	if err != nil {
		fmt.Println(err)
		return 1
	}
	fmt.Println("allowed")
	return 0
}

// sealed makes a file that is open for reading unchangeable for ever.
func sealed(path string) error {
	fd, err := unix.Open(path, unix.O_RDONLY, 0)
	if err != nil {
		return err
	}
	// struct fsverity_enable_arg: version 1, SHA-256, blocks of 4096 bytes.
	argument := [32]uint32{1, 1, 4096}
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), unix.FS_IOC_ENABLE_VERITY, uintptr(unsafe.Pointer(&argument[0])))
	if errno != 0 {
		return errno
	}
	return nil
}

// signalled makes another process the owner of a socket that then has news.
func signalled(request, process int) error {
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err != nil {
		return err
	}
	owner, on := int32(process), int32(1)
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(pair[0]), uintptr(request), uintptr(unsafe.Pointer(&owner))); errno != 0 {
		return errno
	}
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(pair[0]), 0x5452 /* FIOASYNC */, uintptr(unsafe.Pointer(&on))); errno != 0 {
		return errno
	}
	_, err = unix.Write(pair[1], []byte("news"))
	return err
}

func ownFilter(flags uintptr, filter []instruction) error {
	table := unix.SockFprog{
		Len:    uint16(len(filter)),
		Filter: (*unix.SockFilter)(unsafe.Pointer(&filter[0])),
	}
	_, _, errno := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, flags, uintptr(unsafe.Pointer(&table)))
	runtime.KeepAlive(filter)
	if errno != 0 {
		return errno
	}
	return nil
}

// aroundTheSupervisor asks for a listener below the fence, lets every mode
// change of its own continue in the kernel, and changes a mode.
func aroundTheSupervisor(path string) error {
	runtime.LockOSThread() // The filter is this thread's.
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return err
	}
	listener, err := install([]instruction{{bpfLoad, 0, 0, dataCall}, {bpfEqual, 0, 1, unix.SYS_FCHMODAT}, answer(actionNotify), answer(actionAllow)})
	fmt.Println("listener:", err)
	if err == nil {
		b := &broker{listener: listener}
		go func() {
			for {
				var n notice
				if b.control(unix.SECCOMP_IOCTL_NOTIF_RECV, unsafe.Pointer(&n)) == 0 {
					reply := answered{
						ID:    n.ID,
						Flags: unix.SECCOMP_USER_NOTIF_FLAG_CONTINUE,
					}
					_ = b.control(unix.SECCOMP_IOCTL_NOTIF_SEND, unsafe.Pointer(&reply))
				}
			}
		}()
	}
	return unix.Fchmodat(unix.AT_FDCWD, path, 0o777, 0)
}

// engine starts the plan in a file and waits to be killed.
func engine(path string, without []string) int {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 2
	}
	var plan Plan
	if json.Unmarshal(raw, &plan) != nil {
		return 2
	}
	p, err := Start(context.Background(), Launch{
		Plan:   plan,
		Stdout: os.Stdout,
		Stderr: io.Discard,
		Check:  func() error { return nil },
		extra:  without,
	})
	if err != nil {
		fmt.Println(err)
		return 1
	}
	_, _ = p.Wait()
	return 0
}

type output struct {
	mutex  sync.Mutex
	buffer bytes.Buffer
}

func (o *output) Write(data []byte) (int, error) {
	o.mutex.Lock()
	defer o.mutex.Unlock()
	return o.buffer.Write(data)
}

func (o *output) String() string {
	o.mutex.Lock()
	defer o.mutex.Unlock()
	return o.buffer.String()
}

// kernel names what enforces the rules of a run.
func kernel() string {
	var name unix.Utsname
	_ = unix.Uname(&name)
	return fmt.Sprintf("kernel %s, Landlock ABI %d", unix.ByteSliceToString(name.Release[:]), landlockVersion())
}

type fixture struct {
	base   string
	work   string
	other  string
	probe  string
	plan   Plan
	system System
}

func identified(t *testing.T, path string, access Access) Tree {
	t.Helper()
	var status unix.Stat_t
	if err := unix.Lstat(path, &status); err != nil {
		t.Fatal(err)
	}
	return Tree{
		Path:   path,
		Device: uint64(status.Dev),
		Inode:  status.Ino,
		Access: access,
	}
}

func put(t *testing.T, path, text string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
}

func fenced(t *testing.T) *fixture {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("NOT RUN: the fence refuses root, and so does this test")
	}
	t.Log(kernel())
	if landlockVersion() < minimumLandlock {
		t.Fatal("this kernel cannot fence a command")
	}
	system, err := Survey(context.Background())
	if err != nil {
		t.Fatal("survey", err)
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{
		base:   base,
		work:   filepath.Join(base, "work"),
		other:  filepath.Join(base, "other"),
		system: system,
	}
	for path, mode := range map[string]os.FileMode{
		f.work:                               0o755,
		f.other:                              0o755,
		filepath.Join(base, "farol-scratch"): 0o700,
		filepath.Join(base, "state"):         0o700,
	} {
		if err := os.Mkdir(path, mode); err != nil {
			t.Fatal(err)
		}
	}
	put(t, filepath.Join(f.other, "secret"), "outside-secret\n", 0o644)
	put(t, filepath.Join(f.work, "inside"), "inside-text\n", 0o644)
	f.plan = Plan{
		Executable:  system.Tools[0],
		Environment: []string{"PATH=/usr/bin:/bin", "LANG=C"},
		Cwd:         f.work,
		System:      system.Trees,
		Files:       system.Files,
		Roots:       []Tree{identified(t, f.work, Write)},
		Scratch:     identified(t, filepath.Join(base, "farol-scratch"), Private),
		Shields: []Shield{{Path: filepath.Join(base, "state")}, {
			Path:      system.Engine.Path,
			WriteOnly: true,
		}},
		Budget: time.Minute,
	}
	return f
}

// withProbe puts this test binary where the command may execute it.
func (f *fixture) withProbe(t *testing.T) *fixture {
	t.Helper()
	image, err := os.ReadFile("/proc/self/exe")
	if err != nil {
		t.Fatal(err)
	}
	f.probe = filepath.Join(f.work, "probe")
	if err := os.WriteFile(f.probe, image, 0o755); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fixture) start(t *testing.T, script string, without ...string) (*Process, *output, *output, error) {
	t.Helper()
	plan := f.plan
	if script != "" {
		plan.Arguments = []string{"--noprofile", "--norc", "-c", script}
	}
	stdout, stderr := &output{}, &output{}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	p, err := Start(ctx, Launch{
		Plan:   plan,
		Input:  []byte("typed\n"),
		Stdout: stdout,
		Stderr: stderr,
		Check:  func() error { return nil },
		extra:  without,
	})
	return p, stdout, stderr, err
}

func (f *fixture) run(t *testing.T, script string, without ...string) (Result, string, string) {
	t.Helper()
	p, stdout, stderr, err := f.start(t, script, without...)
	if err != nil {
		t.Fatal("start", err)
	}
	result, err := p.Wait()
	if err != nil {
		t.Fatal("wait", err)
	}
	return result, stdout.String(), stderr.String()
}

func code(r Result) int {
	if r.Code == nil {
		return -r.Signal
	}
	return *r.Code
}

func complete(t *testing.T, r Result) {
	t.Helper()
	if !r.Exited || !r.Drained || !r.Clean || !r.Supervised {
		t.Fatalf("incomplete: %+v", r)
	}
}

func TestCommandWorksInsideAnApprovedDirectory(t *testing.T) {
	f := fenced(t)
	result, stdout, stderr := f.run(t, `set -e
cat inside; cat; printf made > made; mkdir -p deep/er; mv made deep/er/moved; cat deep/er/moved
ln -s ../inside deep/link; cat deep/link; ln inside hard; echo more >> hard; tail -n1 inside
printf '#!/bin/sh\necho ran\n' > tool; chmod 755 tool; ./tool; touch -d @1000000000 inside; chmod 600 inside; cp -p inside copy
rm -r deep; echo temporary > `+f.plan.Scratch.Path+`/x; cat `+f.plan.Scratch.Path+`/x; cat <(echo substituted); exit 7`)
	complete(t, result)
	if want := "inside-text\ntyped\nmadeinside-text\nmore\nran\ntemporary\nsubstituted\n"; stdout != want || code(result) != 7 {
		t.Fatalf("%q %q %d", stdout, stderr, code(result))
	}
	for _, name := range []string{"inside", "copy"} {
		info, err := os.Stat(filepath.Join(f.work, name))
		if err != nil || info.Mode().Perm() != 0o600 || info.ModTime().Unix() != 1000000000 {
			t.Fatal(name, info, err)
		}
	}
}

func TestEnvironmentAndDescriptorsAreTheDeclaredOnes(t *testing.T) {
	t.Setenv("FAROL_TEST_AMBIENT", "ambient-secret")
	f := fenced(t)
	for _, tool := range f.system.Tools {
		if filepath.Base(tool.Path) == "env" {
			f.plan.Executable = tool
		}
	}
	if f.plan.Executable == f.system.Tools[0] {
		t.Fatal("this host has no env")
	}
	f.plan.Environment = []string{"ONE=1", "TWO=two words", "EMPTY="}
	result, stdout, _ := f.run(t, "")
	complete(t, result)
	if stdout != "ONE=1\nTWO=two words\nEMPTY=\n" {
		t.Fatalf("%q", stdout)
	}
	f.plan.Executable = f.system.Tools[0]
	result, stdout, stderr := f.withProbe(t).run(t, `./probe descriptors x; ulimit -c`)
	complete(t, result)
	if stdout != "allowed\n0\n" {
		t.Fatalf("%q %q", stdout, stderr)
	}
}

func TestLargeOutputIsDrained(t *testing.T) {
	f := fenced(t)
	result, stdout, _ := f.run(t, "head -c 9000000 /dev/zero; echo end")
	complete(t, result)
	if len(stdout) != 9000004 || !strings.HasSuffix(stdout, "end\n") {
		t.Fatal(len(stdout))
	}
}

func TestAMissingKernelFeatureIsRefusedBeforeTheCommand(t *testing.T) {
	f := fenced(t)
	p, _, _, err := f.start(t, "touch ran", oldKernel)
	var refused *Refusal
	if p != nil || !errors.As(err, &refused) || refused.Reason != Confined {
		t.Fatal(p, err)
	}
	if _, err := os.Stat(filepath.Join(f.work, "ran")); !os.IsNotExist(err) {
		t.Fatal("a refused command ran", err)
	}
	if result, _, _ := f.run(t, "touch ran"); code(result) != 0 {
		t.Fatal("control", result)
	}
}

func TestTheLastCheckDecides(t *testing.T) {
	f := fenced(t)
	f.plan.Arguments = []string{"-c", "touch ran"}
	for name, launch := range map[string]Launch{
		"refused": {Check: func() error { return errors.New("revoked") }},
		"missing": {},
	} {
		launch.Plan, launch.Stdout, launch.Stderr = f.plan, io.Discard, io.Discard
		var refused *Refusal
		if p, err := Start(context.Background(), launch); p != nil || !errors.As(err, &refused) || refused.Reason != Admission {
			t.Fatal(name, p, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	var refused *Refusal
	if p, err := Start(ctx, Launch{
		Plan:   f.plan,
		Stdout: io.Discard,
		Stderr: io.Discard,
		Check:  func() error { cancel(); return nil },
	}); p != nil || !errors.As(err, &refused) {
		t.Fatal(p, err)
	}
	if _, err := os.Stat(filepath.Join(f.work, "ran")); !os.IsNotExist(err) {
		t.Fatal("a refused command ran", err)
	}
}

// alive finds the processes whose arguments hold a marker.
func alive(marker string) []int {
	entries, _ := os.ReadDir("/proc")
	var out []int
	for _, entry := range entries {
		var pid int
		if _, err := fmt.Sscan(entry.Name(), &pid); err != nil {
			continue
		}
		raw, err := os.ReadFile("/proc/" + entry.Name() + "/cmdline")
		if err == nil && slices.Contains(strings.Split(string(raw), "\x00"), marker) {
			out = append(out, pid)
		}
	}
	return out
}

func eventually(t *testing.T, what string, check func() bool) {
	t.Helper()
	for limit := time.Now().Add(15 * time.Second); time.Now().Before(limit); time.Sleep(10 * time.Millisecond) {
		if check() {
			return
		}
	}
	t.Fatal(what)
}

func TestAKilledEngineLeavesNoProcess(t *testing.T) {
	t.Run("at once", func(t *testing.T) { killedEngine(t) })
	// The supervisor goes on after the engine and its own patience have ended.
	t.Run("late", func(t *testing.T) { killedEngine(t, lateSweep) })
}

func killedEngine(t *testing.T, without ...string) {
	f := fenced(t)
	marker := fmt.Sprintf("3%06d", os.Getpid())
	f.plan.Arguments = []string{"-c", "(setsid sleep " + marker + " &) ; setsid sleep " + marker + " & echo ready; sleep " + marker}
	raw, err := json.Marshal(f.plan)
	if err != nil {
		t.Fatal(err)
	}
	plan := filepath.Join(f.base, "plan.json")
	put(t, plan, string(raw), 0o600)
	command := exec.Command("/proc/self/exe", append([]string{"engine", plan}, without...)...)
	stdout, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || line != "ready\n" {
		t.Fatal(line, err)
	}
	eventually(t, "the processes did not start", func() bool { return len(alive(marker)) == 3 })
	if err := command.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = command.Wait()
	eventually(t, "a process outlived the engine", func() bool { return len(alive(marker)) == 0 })
}

func TestALostSupervisorIsUnknownAndEndsTheCommand(t *testing.T) {
	f := fenced(t)
	marker := fmt.Sprintf("4%06d", os.Getpid())
	p, stdout, _, err := f.start(t, "echo ready; exec sleep "+marker)
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "no start", func() bool { return stdout.String() == "ready\n" && len(alive(marker)) == 1 })
	if err := p.supervisor.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	result, err := p.Wait()
	if err != nil || result.Exited || result.Supervised || result.Clean {
		t.Fatalf("%+v %v", result, err)
	}
	if err := p.Kill(); !errors.Is(err, ErrUnknown) {
		t.Fatal(err)
	}
	eventually(t, "the command outlived its supervisor", func() bool { return len(alive(marker)) == 0 })
}

func TestALostStageIsNoStart(t *testing.T) {
	f := fenced(t)
	p, _, _, err := f.start(t, "touch ran", lostStage)
	if p == nil || !errors.Is(err, ErrUnknown) {
		t.Fatal("a stage that died before the command counts as a start", p, err)
	}
	if err := p.Kill(); err != nil && !errors.Is(err, ErrUnknown) {
		t.Fatal(err)
	}
	if result, err := p.Wait(); err != nil || result.Exited {
		t.Fatalf("the stage's end was told as the command's: %+v %v", result, err)
	}
	// A command that ends at once is a start all the same.
	for range 20 {
		result, _, _ := f.run(t, "exit 9")
		complete(t, result)
		if code(result) != 9 {
			t.Fatal(result)
		}
	}
}

// The engine raises its own soft limit of open files, as every Go program does.
func TestTheCommandGetsTheOriginalLimitOfOpenFiles(t *testing.T) {
	f := fenced(t)
	f.plan.Arguments = []string{"--noprofile", "--norc", "-c", "ulimit -Sn; ulimit -Hn"}
	raw, err := json.Marshal(f.plan)
	if err != nil {
		t.Fatal(err)
	}
	plan := filepath.Join(f.base, "plan.json")
	put(t, plan, string(raw), 0o600)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("/bin/bash", "-c", `ulimit -Sn 300 && ulimit -Hn 700 && exec "$0" engine "$1"`, self, plan).Output()
	if err != nil || string(out) != "300\n700\n" {
		t.Fatalf("%q %v", out, err)
	}
}
