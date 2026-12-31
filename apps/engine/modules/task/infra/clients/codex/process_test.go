//go:build darwin || linux

package codex

// Lead-only, original proxy lifetime/physical-selection evidence. No vendor
// protocol, provider, installed profile, process lookup or descendant claim.
import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	domain "github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Fixed bytes, shell builtins only: no descendants, external sleep or network.
// The ten-second self-exit is independent of Close; it never upgrades an
// unknown Close/Wait. TERM proof is written before exit by this exact child.
const nativeProxyFixtureImage = `#!/bin/bash
[ "$#" -eq 4 ] && [ "$1" = app-server ] && [ "$2" = proxy ] && [ "$3" = --sock ] && [ "$4" = "$HOME/p.sock" ] || exit 64
trap 'printf "%s\n" "$$" > "$HOME/term.pid"; exit 0' TERM
printf '%s\n' "$$" > "$HOME/child.pid" || exit 65
SECONDS=0
while [ "$SECONDS" -lt 10 ]; do
  IFS= read -r -t 1 unused || :
done
exit 70
`

type nativeProxyFixture struct {
	ctx       context.Context
	root      string
	rootInfo  os.FileInfo
	selection Selection
	boundary  Boundary
	listeners []*net.UnixListener
	mu        sync.Mutex
	original  *nativeProcess
	launched  bool
	logFailed bool
	retain    atomic.Bool
	complete  bool
}

// No TempDir: testing's automatic deletion would destroy unknown evidence.
func newNativeProxyFixture(t *testing.T, ctx context.Context) *nativeProxyFixture {
	t.Helper()
	root, err := os.MkdirTemp(temporaryRoot, "farol-proxy-")
	if err != nil {
		t.Fatal(err)
	}
	f := &nativeProxyFixture{ctx: ctx, root: root, boundary: NativeBoundary()}
	t.Logf("fresh synthetic proxy root: %s", root)
	t.Cleanup(func() { f.cleanup(t) })
	f.rootInfo, err = os.Lstat(root)
	if err != nil {
		t.Fatal(err)
	}
	s := testSelection() // Synthetic value witness only; replace every host path.
	s.ScratchRoot, s.ExecutablePath = filepath.Join(root, "s"), filepath.Join(root, "proxy")
	s.SocketPath, s.ExpectedCodexHome = filepath.Join(s.ScratchRoot, "p.sock"), filepath.Join(root, "unused-home")
	repo := filepath.Join(root, "repo")
	for _, dir := range []string{s.ScratchRoot, repo} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	// Hand-built unborn metadata: this fixture needs no Git/CLT installation.
	for _, dir := range []string{filepath.Join(repo, ".git", "objects"), filepath.Join(repo, ".git", "refs")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(repo, ".git", "HEAD"), []byte("ref: refs/heads/unborn\n"), 0600); err != nil {
		t.Fatal(err)
	}
	_, stat, err := metadata(repo)
	if err != nil {
		t.Fatal(err)
	}
	s.Binding.Project = task.Root{Path: repo, Device: strconv.FormatUint(uint64(stat.Dev), 10), Inode: strconv.FormatUint(stat.Ino, 10), GitCommonDirectory: filepath.Join(repo, ".git")}
	s.Binding.Writer = s.Binding.Project
	if err := os.WriteFile(s.ExecutablePath, []byte(nativeProxyFixtureImage), 0700); err != nil {
		t.Fatal(err)
	}
	s.ExecutableSHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte(nativeProxyFixtureImage)))
	f.selection = s
	f.listen(t)
	f.record("synthetic selection=%+v", s)
	for _, path := range []string{root, repo, s.ScratchRoot, s.SocketPath, s.ExecutablePath} {
		_, stat, err := metadata(path)
		if err != nil {
			t.Fatal(err)
		}
		f.record("original path=%s identity=%s uid=%d", path, identity(stat), stat.Uid)
	}
	if err := f.boundary.Verify(ctx, s); err != nil {
		f.record("original Verify=%v", err)
		t.Fatal("original NativeBoundary Verify refused; no launch", err)
	}
	f.record("original Verify=known-valid")
	f.mu.Lock()
	logFailed := f.logFailed
	f.mu.Unlock()
	if logFailed {
		t.Fatal("original selection evidence unavailable; retain root, no launch")
	}
	return f
}

func (f *nativeProxyFixture) listen(t *testing.T) {
	t.Helper()
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: f.selection.SocketPath, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	l.SetUnlinkOnClose(false) // Preserve the original socket inode on uncertainty.
	f.listeners = append(f.listeners, l)
}

// Local synthetic diagnostics, not a production receipt/schema or transcript.
func (f *nativeProxyFixture) record(format string, args ...any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	file, err := os.OpenFile(filepath.Join(f.root, "qualification.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		f.logFailed = true
		return
	}
	_, err = fmt.Fprintf(file, format+"\n", args...)
	closeErr := file.Close()
	f.logFailed = f.logFailed || err != nil || closeErr != nil
}

func (f *nativeProxyFixture) launch(ctx context.Context, s Selection) (Process, error) {
	f.mu.Lock()
	f.launched = true
	f.mu.Unlock()
	p, err := f.boundary.Launch(ctx, s) // ORIGINAL port, context and argv.
	native, _ := p.(*nativeProcess)
	f.mu.Lock()
	f.original = native
	f.mu.Unlock()
	f.record("original Launch process=%p error=%v", native, err)
	if err != nil || native == nil {
		f.retain.Store(true)
	}
	return p, err
}

func nativeProxyAwait(t *testing.T, ctx context.Context, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("bounded original observation incomplete; retain evidence", ctx.Err())
	}
}

func (f *nativeProxyFixture) ready(t *testing.T, p *nativeProcess) {
	t.Helper()
	if p == nil || p.cmd.Process == nil || p.cmd.Path != f.selection.ExecutablePath || p.cmd.Dir != f.selection.ScratchRoot ||
		!reflect.DeepEqual(p.cmd.Args, []string{f.selection.ExecutablePath, "app-server", "proxy", "--sock", f.selection.SocketPath}) ||
		!reflect.DeepEqual(p.cmd.Env, []string{"HOME=" + f.selection.ScratchRoot, proxyPath, "NO_COLOR=1", "TERM=dumb"}) || p.cmd.Cancel != nil {
		t.Fatal("original native child/selection missing or replaced")
	}
	f.record("original child PID=%d argv=%q cwd=%s", p.cmd.Process.Pid, p.cmd.Args, p.cmd.Dir)
	ctx, cancel := context.WithTimeout(f.ctx, 2*time.Second)
	defer cancel()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		data, err := os.ReadFile(filepath.Join(f.selection.ScratchRoot, "child.pid"))
		if err == nil && string(data) == strconv.Itoa(p.cmd.Process.Pid)+"\n" {
			return // Trap installed before marker; no PID lookup/signal probe.
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal("child readiness evidence unreadable", err)
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatal("original native child readiness unknown")
		}
	}
}

// Only observe the SAME existing cmd.Wait collector, never another Wait/signal.
func (f *nativeProxyFixture) observeExit(t *testing.T, p *nativeProcess) {
	t.Helper()
	ctx, cancel := context.WithTimeout(f.ctx, 12*time.Second)
	defer cancel()
	nativeProxyAwait(t, ctx, p.done)
	state := p.cmd.ProcessState // p.done synchronizes the original cmd.Wait.
	f.record("same child exit state=%v", state)
	data, err := os.ReadFile(filepath.Join(f.selection.ScratchRoot, "term.pid"))
	if state == nil || state.Pid() != p.cmd.Process.Pid || !state.Success() || err != nil || string(data) != strconv.Itoa(state.Pid())+"\n" {
		t.Fatal("exact child exit/TERM proof missing; no cleanup upgrade", err)
	}
}

func (f *nativeProxyFixture) cleanup(t *testing.T) {
	// Close exact test-owned socket handles once; never unlink unknown evidence.
	for _, l := range f.listeners {
		if err := l.Close(); err != nil {
			f.retain.Store(true)
			t.Error("original socket close unknown", err)
		}
	}
	f.mu.Lock()
	p, launched := f.original, f.launched
	f.mu.Unlock()
	exited := !launched
	if p != nil {
		// No cleanup signal. The fixture has its own finite self-exit even if a
		// test aborts before Close. A hard test timeout keeps the root by default.
		select {
		case <-p.done:
			exited = p.cmd.ProcessState != nil
		case <-time.After(12 * time.Second):
		}
	}
	f.record("cleanup same-child-exited=%t complete=%t retained-unknown=%t", exited, f.complete, f.retain.Load())
	f.mu.Lock()
	logFailed := f.logFailed
	f.mu.Unlock()
	if logFailed || !exited {
		t.Error("original evidence/exit collector incomplete; retain root")
	}
	if t.Failed() || !f.complete || f.retain.Load() || logFailed || !exited {
		t.Logf("RETAINED synthetic original evidence: %s; no retry/escalation/replacement", f.root)
		return
	}
	info, err := os.Lstat(f.root)
	real, realErr := filepath.EvalSymlinks(f.root)
	if err != nil || realErr != nil || real != f.root || !os.SameFile(f.rootInfo, info) {
		t.Error("fixture root changed; retain evidence")
		return
	}
	if err := os.RemoveAll(f.root); err != nil {
		t.Error("one owned fixture deletion unconfirmed; no retry", err)
	}
}

// Counting and a Launch RETURN barrier only. Every operation delegates to the
// SAME real nativeProcess, with no substituted result, context or executor.
type nativeProxyCounted struct {
	*nativeProcess
	fixture                      *nativeProxyFixture
	closes, waits, reads, writes atomic.Int32
	waitRemaining                atomic.Int64
	waitDeadline                 atomic.Int64
	waitHasDeadline              atomic.Bool
}

func (p *nativeProxyCounted) Read(b []byte) (int, error) {
	p.reads.Add(1)
	return p.nativeProcess.Read(b)
}
func (p *nativeProxyCounted) Write(b []byte) (int, error) {
	p.writes.Add(1)
	return p.nativeProcess.Write(b)
}
func (p *nativeProxyCounted) Close() error {
	p.closes.Add(1)
	err := p.nativeProcess.Close()
	p.fixture.record("original Process.Close=%v", err)
	if err != nil {
		p.fixture.retain.Store(true)
	}
	return err
}
func (p *nativeProxyCounted) Wait(ctx context.Context) error {
	p.waits.Add(1)
	deadline, ok := ctx.Deadline()
	p.waitHasDeadline.Store(ok)
	p.waitDeadline.Store(deadline.UnixNano())
	if !ok {
		p.fixture.retain.Store(true)
	}
	p.waitRemaining.Store(int64(time.Until(deadline)))
	err := p.nativeProcess.Wait(ctx)
	p.fixture.record("original Process.Wait deadline=%s error=%v", deadline.Format(time.RFC3339Nano), err)
	if err != nil {
		p.fixture.retain.Store(true)
	}
	return err
}

type nativeProxyRegistration struct {
	Boundary
	fixture           *nativeProxyFixture
	started, released chan struct{}
	once              sync.Once
	launches          atomic.Int32
	process           *nativeProxyCounted // Published by started; never replaced.
}

func (b *nativeProxyRegistration) Launch(ctx context.Context, s Selection) (Process, error) {
	if b.launches.Add(1) != 1 {
		b.fixture.retain.Store(true)
		b.fixture.record("unexpected second Launch blocked by counting instrumentation")
		return nil, task.ErrUnknown // Fail the count assertion; never start another child.
	}
	p, err := b.fixture.launch(ctx, s)
	if native, ok := p.(*nativeProcess); ok {
		b.process = &nativeProxyCounted{nativeProcess: native, fixture: b.fixture}
	}
	close(b.started)
	if err != nil || b.process == nil {
		return p, err
	}
	select {
	case <-b.released:
	case <-b.fixture.ctx.Done(): // Finite barrier; does not launch again.
	}
	return b.process, err
}
func (b *nativeProxyRegistration) release() { b.once.Do(func() { close(b.released) }) }

func nativeProxyLateRegistration(t *testing.T, ctx context.Context, expired bool) {
	f := newNativeProxyFixture(t, ctx)
	b := &nativeProxyRegistration{Boundary: f.boundary, fixture: f, started: make(chan struct{}), released: make(chan struct{})}
	t.Cleanup(b.release)
	c, err := New(Options{Selection: f.selection, Boundary: b, Now: func() time.Time { return f.selection.GrantedAt.Add(time.Minute) }, Recheck: func(context.Context, task.Binding) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	read := make(chan struct {
		err       error
		disclosed bool
	}, 1)
	go func() {
		out, err := c.Observe(ctx, f.selection.Binding, task.Reference{ThreadID: "synthetic-thread", TurnID: "synthetic-turn"})
		read <- struct {
			err       error
			disclosed bool
		}{err, out.Result != ""}
	}()
	nativeProxyAwait(t, ctx, b.started)
	if b.process == nil {
		t.Fatal("original native Launch failed; no replacement")
	}
	f.ready(t, b.process.nativeProcess)
	closed := make(chan error, 1)
	started := time.Now()
	go func() {
		err := c.Close(context.Background())
		f.record("original Client.Close=%v expired-registration=%t", err, expired)
		closed <- err
	}()
	nativeProxyAwait(t, ctx, c.lifetime.Done())
	c.mu.Lock()
	expectedDeadline, expectedHasDeadline := c.closeCtx.Deadline()
	c.mu.Unlock()
	var closeErr error
	if expired {
		f.retain.Store(true) // Retain this original unknown even after observed exit.
		select {
		case closeErr = <-closed:
		case <-ctx.Done():
			t.Fatal("original Close did not reach its bound")
		}
		if !errors.Is(closeErr, task.ErrUnknown) || time.Since(started) < 1800*time.Millisecond || time.Since(started) > 3*time.Second {
			t.Fatal("original unregistered cleanup lost its two-second bound", closeErr)
		}
	} else {
		select {
		case err := <-closed:
			t.Fatal("cleanup completed before original registration", err)
		default:
		}
	}
	if b.process.closes.Load() != 0 || b.process.waits.Load() != 0 {
		t.Fatal("cleanup invented a registered child")
	}
	b.release()
	nativeProxyAwait(t, ctx, c.closeDone)
	if !expired {
		select {
		case closeErr = <-closed:
		case <-ctx.Done():
			t.Fatal("original Close incomplete")
		}
		if closeErr != nil {
			t.Fatal("original cleanup unknown; retain evidence", closeErr)
		}
	}
	select {
	case result := <-read:
		if result.err == nil || result.disclosed {
			t.Fatal("closed original read succeeded or disclosed a result")
		}
	case <-ctx.Done():
		t.Fatal("closed read incomplete")
	}
	f.observeExit(t, b.process.nativeProcess)
	for i := 0; i < 2; i++ {
		err := c.Close(context.Background())
		if (!expired && err != nil) || (expired && !errors.Is(err, task.ErrUnknown)) {
			t.Fatal("retained original Close result changed", err)
		}
		if _, err := c.Observe(ctx, f.selection.Binding, task.Reference{ThreadID: "synthetic-thread", TurnID: "synthetic-turn"}); err == nil {
			t.Fatal("closed original admitted another read")
		}
	}
	c.mu.Lock()
	same := false
	if c.connection != nil {
		owned, ok := c.connection.process.(*clientProcess)
		same = ok && owned.Process == b.process && b.process.nativeProcess == f.original && c.attempted && !c.launching
	}
	c.mu.Unlock()
	remaining := time.Duration(b.process.waitRemaining.Load())
	if !same || !expectedHasDeadline || !b.process.waitHasDeadline.Load() || b.process.waitDeadline.Load() != expectedDeadline.UnixNano() || b.launches.Load() != 1 || b.process.closes.Load() != 1 || b.process.waits.Load() != 1 || b.process.reads.Load() != 0 || b.process.writes.Load() != 0 || remaining > 2*time.Second || expired && remaining > 0 {
		t.Fatal("original process replaced, repeated, performed IO or renewed cleanup budget")
	}
	f.complete = true
}

func TestNativeOriginalProxyLifetimeQualification(t *testing.T) {
	if os.Getenv("FAROL_TASK_NATIVE_PROXY_QUALIFICATION") != "1" {
		t.Skip("Lead-only native lane: set FAROL_TASK_NATIVE_PROXY_QUALIFICATION=1 and select this exact target; SKIP is not qualification")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	if !t.Run("original-close-wait", func(t *testing.T) {
		f := newNativeProxyFixture(t, ctx)
		process, err := f.launch(ctx, f.selection)
		p, ok := process.(*nativeProcess)
		if err != nil || !ok {
			t.Fatal("original native Launch refused/unknown", err)
		}
		f.ready(t, p)
		err = p.Close()
		f.record("original Process.Close=%v", err)
		if err != nil {
			f.retain.Store(true)
			t.Fatal("original termination unknown", err)
		}
		waitCtx, waitCancel := context.WithTimeout(ctx, 2*time.Second)
		defer waitCancel()
		err = p.Wait(waitCtx)
		f.record("original Process.Wait=%v", err)
		if err != nil {
			f.retain.Store(true)
			t.Fatal("original exit unknown", err)
		}
		f.observeExit(t, p)
		f.complete = true
	}) {
		return
	}
	for _, changed := range []string{"executable", "socket", "root"} {
		if !t.Run("verify-changed-"+changed, func(t *testing.T) {
			f := newNativeProxyFixture(t, ctx)
			s := f.selection
			var err error
			switch changed {
			case "executable":
				err = os.WriteFile(s.ExecutablePath, []byte(nativeProxyFixtureImage+"# changed\n"), 0700)
			case "socket":
				err = os.Rename(s.SocketPath, s.SocketPath+"-original")
				if err == nil {
					f.listen(t)
				}
			case "root":
				err = os.Rename(s.Binding.Project.Path, s.Binding.Project.Path+"-original")
				if err == nil {
					err = os.Mkdir(s.Binding.Project.Path, 0700)
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			err = f.boundary.Verify(ctx, s)
			f.record("changed %s Verify=%v; Launch not invoked", changed, err)
			if !errors.Is(err, task.ErrIdentity) {
				t.Fatal("changed physical selection accepted", err)
			}
			if _, err := os.Lstat(filepath.Join(s.ScratchRoot, "child.pid")); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("negative Verify launched a child")
			}
			f.complete = true
		}) {
			return
		}
	}
	if !t.Run("late-original-registration", func(t *testing.T) { nativeProxyLateRegistration(t, ctx, false) }) {
		return
	}
	// Last: retained original cleanup uncertainty must never cause another launch.
	t.Run("expired-original-registration-retained", func(t *testing.T) { nativeProxyLateRegistration(t, ctx, true) })
}

// A real selection under one synthetic root. Verify reads physical metadata
// only; the image is launched only if the scratch pin fails to refuse it. The
// root is kept as evidence while the returned flag is set.
func pinnedScratchSelection(t *testing.T) (Selection, *bool) {
	t.Helper()
	root, err := os.MkdirTemp(temporaryRoot, "farol-pin-")
	if err != nil {
		t.Fatal(err)
	}
	retain := new(bool)
	t.Cleanup(func() {
		if *retain {
			t.Log("child outcome unknown; retained", root)
			return
		}
		_ = os.RemoveAll(root)
	})
	s := testSelection()
	s.ScratchRoot, s.ExecutablePath = filepath.Join(root, "s"), filepath.Join(root, "proxy")
	s.SocketPath, s.ExpectedCodexHome = filepath.Join(root, "p.sock"), filepath.Join(root, "unused-home")
	repo := filepath.Join(root, "repo")
	for _, dir := range []string{s.ScratchRoot, filepath.Join(repo, ".git", "objects"), filepath.Join(repo, ".git", "refs")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(repo, ".git", "HEAD"), []byte("ref: refs/heads/unborn\n"), 0600); err != nil {
		t.Fatal(err)
	}
	_, stat, err := metadata(repo)
	if err != nil {
		t.Fatal(err)
	}
	s.Binding.Project = task.Root{Path: repo, Device: strconv.FormatUint(uint64(stat.Dev), 10), Inode: strconv.FormatUint(stat.Ino, 10), GitCommonDirectory: filepath.Join(repo, ".git")}
	s.Binding.Writer = s.Binding.Project
	if err := os.WriteFile(s.ExecutablePath, []byte(nativeProxyFixtureImage), 0700); err != nil {
		t.Fatal(err)
	}
	s.ExecutableSHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte(nativeProxyFixtureImage)))
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: s.SocketPath, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	_, stat, err = metadata(s.ScratchRoot)
	if err != nil {
		t.Fatal(err)
	}
	s.ScratchDevice, s.ScratchInode = uint64(stat.Dev), stat.Ino
	return s, retain
}

// Err runs a step at one exact consultation of the context.
type steppingContext struct {
	context.Context
	calls, at int
	step      func()
}

func (c *steppingContext) Err() error {
	c.calls++
	if c.calls == c.at {
		c.step()
	}
	return nil
}

func TestNativeBoundaryRefusesAScratchReplacedWhileTheExecutableIsHashed(t *testing.T) {
	s, _ := pinnedScratchSelection(t)
	boundary := NativeBoundary()
	probe := &steppingContext{Context: context.Background()}
	if err := boundary.Verify(probe, s); err != nil {
		t.Fatal("original scratch was refused", err)
	}
	// The last consultation follows every check; the one before it is in the
	// hashing loop, after the first look at the scratch.
	replaced := false
	swap := &steppingContext{Context: context.Background(), at: probe.calls - 1, step: func() {
		replaced = os.Rename(s.ScratchRoot, s.ScratchRoot+".original") == nil && os.Mkdir(s.ScratchRoot, 0700) == nil
	}}
	if err := boundary.Verify(swap, s); !replaced || !errors.Is(err, task.ErrIdentity) {
		t.Fatal("scratch replaced during verification was accepted", replaced, err)
	}
}

func TestNativeProcessWaitNeedsAnObservedExit(t *testing.T) {
	for _, exited := range []bool{true, false} {
		p := &nativeProcess{done: make(chan struct{}), exited: exited}
		close(p.done)
		if err := p.Wait(context.Background()); errors.Is(err, task.ErrUnknown) == exited {
			t.Fatal("collector end was read as", err, "with exit", exited)
		}
	}
}

// A child that ended by itself is collected before the collector says so. Close
// in between has nothing to signal, and only the observed exit makes it known.
func TestNativeProcessCloseOfAChildThatHasJustEnded(t *testing.T) {
	for _, exited := range []bool{true, false} {
		cmd := exec.Command("/bin/sh", "-c", "exit 0")
		stdin, inErr := cmd.StdinPipe()
		stdout, outErr := cmd.StdoutPipe()
		stderr, diagnosticErr := cmd.StderrPipe()
		if err := errors.Join(inErr, outErr, diagnosticErr); err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		if err := cmd.Wait(); err != nil {
			t.Fatal(err)
		}
		p := &nativeProcess{cmd: cmd, stdin: stdin, stdout: stdout, stderr: stderr, done: make(chan struct{})}
		if err := p.Close(); err != nil {
			t.Fatal("a child that had ended was read as a refused signal", err)
		}
		p.exited = exited
		close(p.done)
		if err := p.Wait(context.Background()); errors.Is(err, task.ErrUnknown) == exited {
			t.Fatal("exit was read as", err, "with exit", exited)
		}
	}
}

func TestNativeBoundaryRefusesAScratchReplacedBeforeItsFirstVerification(t *testing.T) {
	ctx := context.Background()
	s, retain := pinnedScratchSelection(t)
	if err := NativeBoundary().Verify(ctx, s); err != nil {
		t.Fatal("original scratch was refused", err)
	}
	for name, change := range map[string]func(*Selection){
		"device": func(s *Selection) { s.ScratchDevice++ },
		"inode":  func(s *Selection) { s.ScratchInode++ },
	} {
		crossed := s
		change(&crossed)
		if err := NativeBoundary().Verify(ctx, crossed); !errors.Is(err, task.ErrIdentity) {
			t.Error("crossed scratch identity accepted", name, err)
		}
	}
	// Keep the original inode alive so the replacement cannot reuse it.
	if err := os.Rename(s.ScratchRoot, s.ScratchRoot+".original"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(s.ScratchRoot, 0700); err != nil {
		t.Fatal(err)
	}
	boundary := NativeBoundary()
	if err := boundary.Verify(ctx, s); !errors.Is(err, task.ErrIdentity) {
		t.Error("replaced scratch became the first baseline", err)
	}
	process, err := boundary.Launch(ctx, s)
	if process != nil {
		*retain = true
		closed := process.Close()
		wait, cancel := context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
		*retain = errors.Join(closed, process.Wait(wait)) != nil
		t.Fatal("proxy launched into a replaced scratch")
	}
	if !errors.Is(err, task.ErrIdentity) {
		t.Fatal("replaced scratch launch was not refused", err)
	}
}

// paddedSelection is a pinned selection whose executable is large enough that
// reading it shows in how often a verification consults its context: hashing
// consults it once for every 32 KiB.
func paddedSelection(t *testing.T) (Selection, *bool) {
	t.Helper()
	s, retain := pinnedScratchSelection(t)
	image := []byte(nativeProxyFixtureImage + strings.Repeat("#", 1<<20))
	if err := os.WriteFile(s.ExecutablePath, image, 0700); err != nil {
		t.Fatal(err)
	}
	s.ExecutableSHA256 = fmt.Sprintf("%x", sha256.Sum256(image))
	return s, retain
}

// consulted verifies s and counts how often the context was asked.
func consulted(t *testing.T, b Boundary, s Selection) int {
	t.Helper()
	probe := &steppingContext{Context: context.Background()}
	if err := b.Verify(probe, s); err != nil {
		t.Fatal(err)
	}
	return probe.calls
}

// settle waits until the files written so far can be rested on.
func settle() { time.Sleep(settled + 500*time.Millisecond) }

func TestNativeBoundaryReadsTheExecutableOnlyWhereItMust(t *testing.T) {
	s, retain := paddedSelection(t)
	b := NativeBoundary()
	// Written just now: its times cannot stand for its bytes yet.
	if first, again := consulted(t, b, s), consulted(t, b, s); again < first {
		t.Fatal("rested on a file written just now", first, again)
	}
	settle()
	read := consulted(t, b, s)
	if rested := consulted(t, b, s); read-rested < 30 {
		t.Fatal("read an unchanged file again", read, rested)
	}
	if other := consulted(t, NativeBoundary(), s); other != read {
		t.Fatal("one boundary's measurement served another", read, other)
	}
	probe := &steppingContext{Context: context.Background()}
	process, err := b.Launch(probe, s)
	if err != nil {
		t.Fatal(err)
	}
	// The image refuses these arguments and leaves at once, so nothing is signalled.
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	*retain = errors.Join(process.Wait(ctx), process.Close()) != nil
	if *retain {
		t.Fatal("child outcome unknown")
	}
	if probe.calls < read {
		t.Fatal("started bytes it had not just read", read, probe.calls)
	}
	// The same bytes under new times are read again and accepted.
	now := time.Now()
	if err := os.Chtimes(s.ExecutablePath, now, now); err != nil {
		t.Fatal(err)
	}
	if again := consulted(t, b, s); again != read {
		t.Fatal("rested on a touched file", read, again)
	}
}

// What one composition read serves all of its boundaries. What a boundary saw
// of the socket stays its own.
func TestNativeBoundariesOfOneCompositionShareOnlyTheReading(t *testing.T) {
	s, _ := paddedSelection(t)
	settle()
	boundary, reads := nativeBoundaries()
	grant, client := boundary(), boundary()
	ctx := context.Background()
	if err := errors.Join(grant.Verify(ctx, s), client.Verify(ctx, s)); err != nil || reads() != 1 {
		t.Fatal("one file was read per boundary", reads(), err)
	}
	// Another socket takes the name, as after a restart of the app server.
	if err := os.Rename(s.SocketPath, s.SocketPath+".old"); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("unix", s.SocketPath)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if err := grant.Verify(ctx, s); !errors.Is(err, task.ErrIdentity) {
		t.Fatal("a boundary forgot the socket it had seen", err)
	}
	if err := boundary().Verify(ctx, s); err != nil || reads() != 1 {
		t.Fatal("a new boundary inherited another's socket, or read again", reads(), err)
	}
}

func TestJournalChecksFoldersWithoutChangingThePinnedSocket(t *testing.T) {
	s, _ := pinnedScratchSelection(t)
	ctx := context.Background()
	b := NativeBoundary().(*nativeBoundary)
	if err := b.Verify(ctx, s); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(s.SocketPath, s.SocketPath+".old"); err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		if err := b.VerifyJournal(ctx, s); err != nil {
			t.Fatal(err)
		}
		if err := b.Verify(ctx, s); !errors.Is(err, task.ErrIdentity) {
			t.Fatal("journal access changed provider authority", err)
		}
	}
	check()
	listener, err := net.Listen("unix", s.SocketPath)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	check()
	if err := os.Rename(s.Binding.Project.GitCommonDirectory, s.Binding.Project.GitCommonDirectory+".old"); err != nil {
		t.Fatal(err)
	}
	if err := b.VerifyJournal(ctx, s); !errors.Is(err, task.ErrIdentity) {
		t.Fatal("accepted a detached project", err)
	}
}

func TestNativeBoundaryRefusesAChangedExecutableItHadRead(t *testing.T) {
	// Each change keeps the size and the modification time.
	changes := map[string]func(path string, data []byte, at time.Time) error{
		"written in place": func(path string, data []byte, at time.Time) error {
			return errors.Join(os.WriteFile(path, data, 0700), os.Chtimes(path, at, at))
		},
		"path swapped": func(path string, data []byte, at time.Time) error {
			return errors.Join(os.WriteFile(path+".new", data, 0700), os.Chtimes(path+".new", at, at), os.Rename(path+".new", path))
		},
	}
	selections := map[string]Selection{}
	for name := range changes {
		selections[name], _ = paddedSelection(t)
	}
	settle()
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			s, b := selections[name], NativeBoundary()
			read := consulted(t, b, s)
			if rested := consulted(t, b, s); read-rested < 30 {
				t.Fatal("nothing was rested on, so this proves nothing", read, rested)
			}
			info, err := os.Stat(s.ExecutablePath)
			if err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(s.ExecutablePath)
			if err != nil {
				t.Fatal(err)
			}
			data[len(data)-1] = '!'
			if err := change(s.ExecutablePath, data, info.ModTime()); err != nil {
				t.Fatal(err)
			}
			if err := b.Verify(context.Background(), s); !errors.Is(err, task.ErrIdentity) {
				t.Fatal("changed executable accepted", err)
			}
		})
	}
}

// What only stops is verified by the Codex it reaches. What may start a turn is
// refused in a folder that is no longer the one it was approved for.
func TestNativeBoundaryVerifiesAStopWithoutItsFolder(t *testing.T) {
	head := func(s Selection) string { return filepath.Join(s.Binding.Project.GitCommonDirectory, "HEAD") }
	for name, tc := range map[string]struct {
		change func(Selection) error
		stops  bool
	}{
		"a branch name that is not followed": {func(s Selection) error {
			return os.WriteFile(head(s), []byte("ref: refs/heads/fix#12\n"), 0600)
		}, true},
		"no HEAD":            {func(s Selection) error { return os.Remove(head(s)) }, true},
		"a moved folder":     {func(s Selection) error { return os.Rename(s.Binding.Writer.Path, s.Binding.Writer.Path+"-moved") }, true},
		"another scratch":    {func(s Selection) error { return os.Rename(s.ScratchRoot, s.ScratchRoot+"-moved") }, false},
		"no socket":          {func(s Selection) error { return os.Remove(s.SocketPath) }, false},
		"another executable": {func(s Selection) error { return os.WriteFile(s.ExecutablePath, []byte("#!/bin/bash\n"), 0700) }, false},
	} {
		s, _ := pinnedScratchSelection(t)
		stop := s
		stop.StopOnly = true
		for _, selected := range []Selection{s, stop} {
			if err := NativeBoundary().Verify(context.Background(), selected); err != nil {
				t.Fatal(name, "refused before the change", err)
			}
		}
		if err := tc.change(s); err != nil {
			t.Fatal(name, err)
		}
		if err := NativeBoundary().Verify(context.Background(), s); !errors.Is(err, task.ErrIdentity) {
			t.Fatal(name, "a selection that may start a turn passed", err)
		}
		if err := NativeBoundary().Verify(context.Background(), stop); tc.stops != (err == nil) {
			t.Fatal(name, "a stop", err)
		}
	}
}

func TestNativeBoundaryHoldsToTheMeasuredServer(t *testing.T) {
	s, _ := pinnedScratchSelection(t)
	ctx := context.Background()
	s.Server = ServerOf(s.SocketPath)
	if s.Server == (domain.ServerIdentity{}) {
		t.Fatal("no server was measured")
	}
	if err := NativeBoundary().Verify(ctx, s); err != nil {
		t.Fatal(err)
	}
	other := s
	other.Server.Inode++
	// A boundary that has seen nothing refuses another server than the selected.
	if err := NativeBoundary().Verify(ctx, other); !errors.Is(err, task.ErrIdentity) {
		t.Fatal("another server than the measured one passed", err)
	}
	if p, err := NativeBoundary().Launch(ctx, other); p != nil || !errors.Is(err, task.ErrIdentity) {
		t.Fatal("a proxy was started for another server", err)
	}
}
