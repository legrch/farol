//go:build linux && amd64

package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// published says whether the profile has its Access Store, which is what a first
// start publishes of it that no later start makes again.
func (fx *fixture) published(t *testing.T) bool {
	t.Helper()
	_, err := os.Lstat(filepath.Join(fx.profile, "computer", "computer-access.json"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return err == nil
}

// desktop sets what the desktop would ask of the next engine of a profile whose
// first start did not finish (neverServed, apps/desktop/bridge/storage.ts), in a
// fresh session: create while no store is published and the profile holds no
// more than is made on the way to one, and else open. It answers what else is
// there.
func (fx *fixture) desktop(t *testing.T) []string {
	t.Helper()
	fx.before, fx.mode = dirty, "open"
	if fx.published(t) {
		return nil
	}
	var other []string
	for directory, allowed := range map[string]string{
		".":                  "chat computer profile.json task",
		"chat":               "",
		"task":               "",
		"computer":           "mutations computer-access.lock .computer-access-first.tmp",
		"computer/mutations": "",
	} {
		entries, err := os.ReadDir(filepath.Join(fx.profile, directory))
		if os.IsNotExist(err) {
			continue
		}
		must(t, err)
		for _, entry := range entries {
			if !slices.Contains(strings.Fields(allowed), entry.Name()) {
				other = append(other, directory+"/"+entry.Name())
			}
		}
	}
	if len(other) == 0 {
		fx.mode = "create"
	}
	return other
}

// first is the command of a desktop whose engine never served. An interrupted
// start that leaves what makes the desktop ask to open over no store fails.
func (fx *fixture) first(t *testing.T) {
	t.Helper()
	if other := fx.desktop(t); len(other) != 0 {
		t.Fatal("the desktop would ask to open over", other)
	}
}

// recovered is a start over what an interrupted first start left, on a disk with
// space: it serves, and so does the one after it.
func (fx *fixture) recovered(t *testing.T) {
	t.Helper()
	fx.first(t)
	e := fx.start(t)
	e.publish("publish-recovered")
	e.end(t)
	fx.first(t)
	fx.start(t).publish("publish-again")
}

// A first start that is killed before any one of its changes to the disk leaves
// a profile that the next start serves. The launch is the product's: it names a
// fresh session, and asks to create until the Access Store is published.
func TestAFirstStartKilledAtAnyChangeStartsAgain(t *testing.T) {
	begin := func(t *testing.T) *fixture {
		fx := newFixture(t)
		fx.first(t)
		return fx
	}
	all, answered := begin(t).cut(t, 0)
	if !answered {
		t.Fatalf("the first start did not answer after %d changes", len(all))
	}
	for nth := 1; nth <= len(all); nth++ {
		t.Run(fmt.Sprintf("%03d", nth), func(t *testing.T) {
			fx := begin(t)
			made, _ := fx.cut(t, nth)
			defer func() {
				if t.Failed() {
					t.Logf("killed after:\n%s", strings.Join(made[max(0, len(made)-3):], "\n"))
				}
			}()
			fx.recovered(t)
		})
	}
}

// Under a file size limit a start leaves a profile that the next one, without
// it, serves. Where no file may grow at all the start is refused with nothing
// published. A write over the limit fails EFBIG, where a full disk would say
// ENOSPC; the engine reads neither apart.
func TestAFirstStartOverAFileSizeLimitStartsAgain(t *testing.T) {
	// The blocks of 512 bytes a file may still grow to.
	for _, blocks := range []int{0, 1, 4} {
		t.Run(fmt.Sprint(blocks), func(t *testing.T) {
			fx := newFixture(t)
			fx.first(t)
			serve := fx.serve("host-full")
			ctx, cancel := context.WithTimeout(context.Background(), answerBound)
			defer cancel()
			full := exec.CommandContext(ctx, "/bin/sh", append([]string{"-c", fmt.Sprintf(`ulimit -f %d; exec "$0" "$@"`, blocks)}, serve.Args...)...)
			full.Env, full.Dir = serve.Env, serve.Dir
			said := &bytes.Buffer{}
			full.Stderr = said
			// Where it must be refused its input stays open, so only a refusal ends
			// it. Elsewhere the end of its input ends an engine that did start.
			if blocks == 0 {
				input, err := full.StdinPipe()
				must(t, err)
				defer func() { _ = input.Close() }()
			}
			err := full.Run()
			t.Logf("with %d blocks: %v %s", blocks, err, said)
			var exit *exec.ExitError
			if blocks == 0 && (ctx.Err() != nil || !errors.As(err, &exit) || fx.published(t)) {
				t.Fatalf("the start was not refused with nothing published: %v %v", err, ctx.Err())
			}
			fx.recovered(t)
		})
	}
}

// cut runs a serve under trace and kills it before its nth change below the
// fixture, or else at its first answer. It lists the changes that were made.
func (fx *fixture) cut(t *testing.T, nth int) (made []string, answered bool) {
	t.Helper()
	// Only the thread that started a traced process may drive it.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	command := fx.serve("host-cut")
	command.SysProcAttr = &syscall.SysProcAttr{Ptrace: true, Setpgid: true}
	input, err := command.StdinPipe()
	must(t, err)
	receive, send, err := os.Pipe()
	must(t, err)
	command.Stdout = send
	must(t, command.Start())
	must(t, send.Close())
	defer func() { _, _ = input.Close(), receive.Close() }()
	newPeer(t, input, receive).start("core.handshake", greeting(), "")

	pid := command.Process.Pid
	var status unix.WaitStatus
	_, err = unix.Wait4(pid, &status, 0, nil)
	must(t, err)
	must(t, unix.PtraceSetOptions(pid, unix.PTRACE_O_TRACECLONE|unix.PTRACE_O_TRACEFORK|unix.PTRACE_O_TRACEVFORK|unix.PTRACE_O_TRACEEXEC|unix.PTRACE_O_TRACESYSGOOD|unix.PTRACE_O_EXITKILL))
	must(t, unix.PtraceSyscall(pid, 0))
	killed := false
	kill := func() { killed = true; _ = unix.Kill(-pid, unix.SIGKILL) }
	bound := time.AfterFunc(answerBound, func() { _ = unix.Kill(-pid, unix.SIGKILL) })
	defer bound.Stop()
	seen, inside := map[int]bool{pid: true}, map[int]bool{}
	for {
		tid, err := unix.Wait4(-1, &status, unix.WALL, nil)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return made, answered
		}
		if !status.Stopped() {
			continue
		}
		deliver := 0
		switch signal := status.StopSignal(); {
		case signal == unix.SIGTRAP|0x80:
			inside[tid] = !inside[tid]
			var registers unix.PtraceRegs
			if !inside[tid] || killed || unix.PtraceGetRegs(tid, &registers) != nil {
				break
			}
			if registers.Orig_rax == unix.SYS_WRITE && registers.Rdi == 1 {
				answered = true
				kill()
			} else if what, ok := change(tid, &registers, fx.root); ok {
				if len(made)+1 == nth {
					kill()
				} else {
					made = append(made, what)
				}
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

// change names what the system call a thread enters is about to alter below
// root.
func change(tid int, registers *unix.PtraceRegs, root string) (string, bool) {
	a, b, c, d := registers.Rdi, registers.Rsi, registers.Rdx, registers.R10
	exists := func(path string) bool { _, err := os.Lstat(path); return err == nil }
	open := func(fd uint64) string {
		path, _ := os.Readlink(fmt.Sprintf("/proc/%d/fd/%d", tid, int32(fd)))
		return path
	}
	at := func(directory, address uint64) string {
		name := text(tid, uintptr(address))
		if filepath.IsAbs(name) {
			return name
		}
		if int32(directory) == unix.AT_FDCWD {
			cwd, _ := os.Readlink(fmt.Sprintf("/proc/%d/cwd", tid))
			return filepath.Join(cwd, name)
		}
		return filepath.Join(open(directory), name)
	}
	var call, path, from string
	switch registers.Orig_rax {
	case unix.SYS_WRITE, unix.SYS_PWRITE64, unix.SYS_WRITEV:
		call, path = "write", open(a)
	case unix.SYS_FTRUNCATE:
		call, path = "truncate", open(a)
	case unix.SYS_OPENAT:
		call, path = "create", at(a, b)
		if c&(unix.O_CREAT|unix.O_TRUNC) == 0 || (c&unix.O_TRUNC == 0 && exists(path)) {
			return "", false
		}
	case unix.SYS_MKDIRAT:
		call, path = "mkdir", at(a, b)
		if exists(path) {
			return "", false
		}
	case unix.SYS_UNLINKAT:
		call, path = "remove", at(a, b)
		if !exists(path) {
			return "", false
		}
	case unix.SYS_RENAMEAT, unix.SYS_RENAMEAT2:
		call, from, path = "rename", at(a, b), at(c, d)
	case unix.SYS_LINKAT:
		call, from, path = "link", at(a, b), at(c, d)
	default:
		return "", false
	}
	if !strings.HasPrefix(path, root+"/") {
		return "", false
	}
	if from != "" {
		from = strings.TrimPrefix(from, root) + " to "
	}
	return call + " " + from + strings.TrimPrefix(path, root), true
}

// text reads the path a system call was given.
func text(tid int, address uintptr) string {
	raw := make([]byte, 0, 256)
	word := make([]byte, 8)
	for len(raw) < 4096 {
		if _, err := unix.PtracePeekData(tid, address+uintptr(len(raw)), word); err != nil {
			break
		}
		if end := bytes.IndexByte(word, 0); end >= 0 {
			return string(append(raw, word[:end]...))
		}
		raw = append(raw, word...)
	}
	return string(raw)
}
