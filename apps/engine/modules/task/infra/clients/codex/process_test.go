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
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	boundaryclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/boundary"
	filesystemclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/filesystem"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
	"github.com/legrch/farol/tests/support/proxyfixture"
)

type nativeProxyFixture struct {
	ctx       context.Context
	root      string
	rootInfo  os.FileInfo
	selection selectionclient.Selection
	boundary  boundaryclient.Boundary
	listeners []*net.UnixListener
	mu        sync.Mutex
	original  boundaryclient.Process
	launched  bool
	logFailed bool
	retain    atomic.Bool
	complete  bool
}

// No TempDir: testing's automatic deletion would destroy unknown evidence.
func newNativeProxyFixture(t *testing.T, ctx context.Context) *nativeProxyFixture {
	t.Helper()
	root, err := os.MkdirTemp(proxyfixture.TemporaryRoot, "farol-proxy-")
	if err != nil {
		t.Fatal(err)
	}
	boundary, _ := boundaryclient.NativeBoundaries()
	f := &nativeProxyFixture{
		ctx:      ctx,
		root:     root,
		boundary: boundary(),
	}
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
	_, stat, err := filesystemclient.Metadata(repo)
	if err != nil {
		t.Fatal(err)
	}
	s.Binding.Project = task.Root{
		Path:               repo,
		Device:             strconv.FormatUint(uint64(stat.Dev), 10),
		Inode:              strconv.FormatUint(stat.Ino, 10),
		GitCommonDirectory: filepath.Join(repo, ".git"),
	}
	s.Binding.Writer = s.Binding.Project
	if err := os.WriteFile(s.ExecutablePath, []byte(proxyfixture.Image), 0700); err != nil {
		t.Fatal(err)
	}
	s.ExecutableSHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte(proxyfixture.Image)))
	f.selection = s
	f.listen(t)
	f.record("synthetic selection=%+v", s)
	for _, path := range []string{root, repo, s.ScratchRoot, s.SocketPath, s.ExecutablePath} {
		_, stat, err := filesystemclient.Metadata(path)
		if err != nil {
			t.Fatal(err)
		}
		f.record("original path=%s device=%d inode=%d uid=%d", path, stat.Dev, stat.Ino, stat.Uid)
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
	l, err := net.ListenUnix("unix", &net.UnixAddr{
		Name: f.selection.SocketPath,
		Net:  "unix",
	})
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

func (f *nativeProxyFixture) launch(ctx context.Context, s selectionclient.Selection) (boundaryclient.Process, error) {
	f.mu.Lock()
	f.launched = true
	f.mu.Unlock()
	p, err := f.boundary.Launch(ctx, s) // ORIGINAL port, context and argv.
	f.mu.Lock()
	f.original = p
	f.mu.Unlock()
	f.record("original Launch process=%p error=%v", p, err)
	if err != nil || p == nil {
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

// The image itself refuses other arguments, another folder and another
// environment: only the selected child writes its marker.
func (f *nativeProxyFixture) ready(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(f.ctx, 2*time.Second)
	defer cancel()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		data, err := os.ReadFile(filepath.Join(f.selection.ScratchRoot, "child.pid"))
		if err == nil && strings.HasSuffix(string(data), "\n") {
			f.record("original child PID=%s", strings.TrimSpace(string(data)))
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

// Only observe the SAME existing collector of the child, never another signal.
func (f *nativeProxyFixture) observeExit(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(f.ctx, 12*time.Second)
	defer cancel()
	f.mu.Lock()
	p := f.original
	f.mu.Unlock()
	waited := p.Wait(ctx)
	f.record("same child exit=%v", waited)
	child, childErr := os.ReadFile(filepath.Join(f.selection.ScratchRoot, "child.pid"))
	ended, endedErr := os.ReadFile(filepath.Join(f.selection.ScratchRoot, "term.pid"))
	if err := errors.Join(waited, childErr, endedErr); err != nil || string(ended) != string(child) {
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
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		exited = p.Wait(ctx) == nil
		cancel()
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
// SAME real process, with no substituted result, context or executor.
type nativeProxyCounted struct {
	boundaryclient.Process
	fixture         *nativeProxyFixture
	closes          atomic.Int32
	waits           atomic.Int32
	reads           atomic.Int32
	writes          atomic.Int32
	waitRemaining   atomic.Int64
	waitDeadline    atomic.Int64
	waitHasDeadline atomic.Bool
}

func (p *nativeProxyCounted) Read(b []byte) (int, error) {
	p.reads.Add(1)
	return p.Process.Read(b)
}

func (p *nativeProxyCounted) Write(b []byte) (int, error) {
	p.writes.Add(1)
	return p.Process.Write(b)
}

func (p *nativeProxyCounted) Close() error {
	p.closes.Add(1)
	err := p.Process.Close()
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
	err := p.Process.Wait(ctx)
	p.fixture.record("original Process.Wait deadline=%s error=%v", deadline.Format(time.RFC3339Nano), err)
	if err != nil {
		p.fixture.retain.Store(true)
	}
	return err
}

type nativeProxyRegistration struct {
	boundaryclient.Boundary
	fixture  *nativeProxyFixture
	started  chan struct{}
	released chan struct{}
	once     sync.Once
	launches atomic.Int32
	process  *nativeProxyCounted // Published by started; never replaced.
}

func (b *nativeProxyRegistration) Launch(ctx context.Context, s selectionclient.Selection) (boundaryclient.Process, error) {
	if b.launches.Add(1) != 1 {
		b.fixture.retain.Store(true)
		b.fixture.record("unexpected second Launch blocked by counting instrumentation")
		return nil, domain.ErrUnknown // Fail the count assertion; never start another child.
	}
	p, err := b.fixture.launch(ctx, s)
	if p != nil {
		b.process = &nativeProxyCounted{
			Process: p,
			fixture: b.fixture,
		}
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
	b := &nativeProxyRegistration{
		Boundary: f.boundary,
		fixture:  f,
		started:  make(chan struct{}),
		released: make(chan struct{}),
	}
	t.Cleanup(b.release)
	c, err := New(Options{
		Selection: f.selection,
		Boundary:  b,
		Now:       func() time.Time { return f.selection.GrantedAt.Add(time.Minute) },
		Recheck:   func(context.Context, task.Binding) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	read := make(chan struct {
		err       error
		disclosed bool
	}, 1)
	go func() {
		out, err := c.Observe(ctx, clientport.ObserveParams{
			Binding: f.selection.Binding,
			At: task.Reference{
				ThreadID: "synthetic-thread",
				TurnID:   "synthetic-turn",
			},
		})
		read <- struct {
			err       error
			disclosed bool
		}{err, out.Result != ""}
	}()
	nativeProxyAwait(t, ctx, b.started)
	if b.process == nil {
		t.Fatal("original native Launch failed; no replacement")
	}
	f.ready(t)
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
		if !errors.Is(closeErr, domain.ErrUnknown) || time.Since(started) < 1800*time.Millisecond || time.Since(started) > 3*time.Second {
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
	f.observeExit(t)
	for i := 0; i < 2; i++ {
		err := c.Close(context.Background())
		if (!expired && err != nil) || (expired && !errors.Is(err, domain.ErrUnknown)) {
			t.Fatal("retained original Close result changed", err)
		}
		if _, err := c.Observe(ctx, clientport.ObserveParams{
			Binding: f.selection.Binding,
			At: task.Reference{
				ThreadID: "synthetic-thread",
				TurnID:   "synthetic-turn",
			},
		}); err == nil {
			t.Fatal("closed original admitted another read")
		}
	}
	c.mu.Lock()
	same := false
	if c.connection != nil {
		owned, ok := c.connection.process.(*clientProcess)
		same = ok && owned.Process == b.process && b.process.Process == f.original && c.attempted && !c.launching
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
		launchCtx, launched := context.WithCancel(ctx)
		p, err := f.launch(launchCtx, f.selection)
		launched() // The child belongs to its owner, not to the call that made it.
		if err != nil || p == nil {
			t.Fatal("original native Launch refused/unknown", err)
		}
		f.ready(t)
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
		f.observeExit(t)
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
				err = os.WriteFile(s.ExecutablePath, []byte(proxyfixture.Image+"# changed\n"), 0700)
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
			if !errors.Is(err, domain.ErrIdentity) {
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
