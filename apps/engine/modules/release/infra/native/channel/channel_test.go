package channel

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
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	inputapp "github.com/legrch/farol/apps/engine/modules/release/app/services/input"
	protocolapp "github.com/legrch/farol/apps/engine/modules/release/app/services/protocol"
	nativeinput "github.com/legrch/farol/apps/engine/modules/release/infra/native/input"
	nativeprotocol "github.com/legrch/farol/apps/engine/modules/release/infra/native/protocol"
	"golang.org/x/sys/unix"
)

// Fixtures exclusively own disposable pipes/socketpairs. They prove Linux byte
// transport behavior, not trusted launch, application validation or Darwin IO.
func pipe(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	var fds [2]int
	if err := unix.Pipe(fds[:]); err != nil {
		t.Fatal(err)
	}
	unix.CloseOnExec(fds[0])
	unix.CloseOnExec(fds[1])
	// Like inherited handles, these blocking files lack Go poller registration.
	r, w := os.NewFile(uintptr(fds[0]), "owned-pipe-read"), os.NewFile(uintptr(fds[1]), "owned-pipe-write")
	t.Cleanup(func() { _ = r.Close(); _ = w.Close() })
	return r, w
}

func socketPair(t *testing.T, kind int) (*os.File, *os.File) {
	t.Helper()
	fds, err := unix.Socketpair(unix.AF_UNIX, kind, 0)
	if errors.Is(err, unix.EPROTONOSUPPORT) {
		t.Skip("this host has no AF_UNIX socket of this type")
	}
	if err != nil {
		t.Fatal(err)
	}
	unix.CloseOnExec(fds[0])
	unix.CloseOnExec(fds[1])
	a, b := os.NewFile(uintptr(fds[0]), "owned-socket-a"), os.NewFile(uintptr(fds[1]), "owned-socket-b")
	t.Cleanup(func() { _ = a.Close(); _ = b.Close() })
	return a, b
}

func take(t *testing.T, ack, cont *os.File) *Channels {
	t.Helper()
	c, err := Take(ack, cont)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func outcome(t *testing.T, err error, code string, uncertain bool) {
	t.Helper()
	var f *Failure
	if !errors.As(err, &f) || f.Code != "helper_channels_"+code || f.Uncertain != uncertain {
		t.Fatalf("got %#v, want %s uncertain=%v", err, code, uncertain)
	}
}

func closed(t *testing.T, f *os.File) {
	t.Helper()
	if _, err := f.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("transferred owner not closed: %v", err)
	}
}

func TestPipesOpaqueFramesAndEOF(t *testing.T) {
	ar, aw := pipe(t)
	cr, cw := pipe(t)
	c := take(t, aw, cr)
	ack := []byte{0, 0xff, '\n', '{'}
	if err := c.Emit(context.Background(), time.Now().Add(time.Second), ack); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(ar)
	if err != nil || !bytes.Equal(got, ack) {
		t.Fatalf("ACK %x %v", got, err)
	}
	closed(t, aw)
	cont := bytes.Repeat([]byte{0xff}, maxFrame)
	if _, err := cw.Write(cont); err != nil {
		t.Fatal(err)
	}
	_ = cw.Close()
	got, err = c.AwaitContinue(context.Background(), time.Now().Add(time.Second))
	if err != nil || !bytes.Equal(got, cont) {
		t.Fatalf("continuation len=%d %v", len(got), err)
	}
	closed(t, cr)
	outcome(t, c.Emit(context.Background(), time.Now().Add(time.Second), ack), "ack_used", true)
	_, err = c.AwaitContinue(context.Background(), time.Now().Add(time.Second))
	outcome(t, err, "continue_used", false)
}

func TestStreamSocketsAndLinger(t *testing.T) {
	a, peer := socketPair(t, unix.SOCK_STREAM)
	b, producer := socketPair(t, unix.SOCK_STREAM)
	raw, _ := a.SyscallConn()
	var setErr error
	if err := raw.Control(func(fd uintptr) {
		setErr = unix.SetsockoptLinger(int(fd), unix.SOL_SOCKET, unix.SO_LINGER, &unix.Linger{Onoff: 1, Linger: 30})
	}); err != nil || setErr != nil {
		t.Fatalf("set linger %v %v", err, setErr)
	}
	c := take(t, a, b)
	var linger *unix.Linger
	_ = raw.Control(func(fd uintptr) { linger, setErr = unix.GetsockoptLinger(int(fd), unix.SOL_SOCKET, unix.SO_LINGER) })
	if setErr != nil || linger.Onoff != 0 {
		t.Fatalf("linger not disabled: %v %v", linger, setErr)
	}
	if err := c.Emit(context.Background(), time.Now().Add(time.Second), []byte("ack")); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(peer)
	if err != nil || string(got) != "ack" {
		t.Fatalf("ACK %q %v", got, err)
	}
	_, _ = producer.Write([]byte("continue"))
	_ = producer.Close()
	got, err = c.AwaitContinue(context.Background(), time.Now().Add(time.Second))
	if err != nil || string(got) != "continue" {
		t.Fatalf("continuation %q %v", got, err)
	}
}

func TestConstructorConsumesOnFailure(t *testing.T) {
	t.Run("missing ACK", func(t *testing.T) {
		r, _ := pipe(t)
		_, err := Take(nil, r)
		outcome(t, err, "ack_required", false)
		closed(t, r)
	})
	t.Run("same pointer", func(t *testing.T) {
		_, w := pipe(t)
		_, err := Take(w, w)
		outcome(t, err, "alias", false)
		closed(t, w)
	})
	t.Run("regular file untouched", func(t *testing.T) {
		f, err := os.CreateTemp(t.TempDir(), "regular")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.WriteString("preserve")
		name := f.Name()
		r, _ := pipe(t)
		_, err = Take(f, r)
		outcome(t, err, "ack_channel", false)
		closed(t, f)
		closed(t, r)
		data, err := os.ReadFile(name)
		if err != nil || string(data) != "preserve" {
			t.Fatalf("regular changed %q %v", data, err)
		}
	})
	for _, which := range []string{"ack", "continue"} {
		t.Run("wrong direction "+which, func(t *testing.T) {
			ar, aw := pipe(t)
			cr, cw := pipe(t)
			a, b := aw, cr
			if which == "ack" {
				a = ar
			} else {
				b = cw
			}
			_, err := Take(a, b)
			outcome(t, err, which+"_channel", false)
			closed(t, a)
			closed(t, b)
		})
	}
	for _, kind := range []int{unix.SOCK_DGRAM, unix.SOCK_SEQPACKET} {
		t.Run("nonstream", func(t *testing.T) {
			a, _ := socketPair(t, kind)
			_, err := Take(a, nil)
			outcome(t, err, "ack_channel", false)
			closed(t, a)
		})
	}
	t.Run("already closed uncertainty", func(t *testing.T) {
		_, w := pipe(t)
		_ = w.Close()
		_, err := Take(w, nil)
		outcome(t, err, "ack_channel", true)
	})
}

func TestContinueRequiresBoundedNonemptyEOF(t *testing.T) {
	for _, tc := range []struct {
		name string
		size int
		seal bool
		want string
	}{
		{"empty", 0, true, "continue_empty"},
		{"overflow", maxFrame + 1, false, "continue_size"},
		{"withheld EOF", maxFrame, false, "deadline"},
		{"no data", 0, false, "deadline"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, aw := pipe(t)
			cr, cw := pipe(t)
			c := take(t, aw, cr)
			if tc.size > 0 {
				if _, err := cw.Write(bytes.Repeat([]byte{'x'}, tc.size)); err != nil {
					t.Fatal(err)
				}
			}
			if tc.seal {
				_ = cw.Close()
			}
			start := time.Now()
			got, err := c.AwaitContinue(context.Background(), start.Add(30*time.Millisecond))
			outcome(t, err, tc.want, false)
			if got != nil || time.Since(start) > time.Second {
				t.Fatalf("unbounded or exposed bytes: %d", len(got))
			}
			closed(t, cr)
		})
	}
}

func TestInvalidEmitConsumesAttempt(t *testing.T) {
	for _, size := range []int{0, maxFrame + 1} {
		ar, aw := pipe(t)
		c := take(t, aw, nil)
		outcome(t, c.Emit(context.Background(), time.Now().Add(time.Second), make([]byte, size)), "ack_size", false)
		got, err := io.ReadAll(ar)
		if err != nil || len(got) != 0 {
			t.Fatalf("invalid write: %x %v", got, err)
		}
		outcome(t, c.Emit(context.Background(), time.Now().Add(time.Second), []byte("retry")), "ack_used", false)
	}
}

func TestBoundsAndCancellationBeforeEffect(t *testing.T) {
	for _, mode := range []string{"zero", "nil context", "expired", "cancelled", "context deadline"} {
		t.Run(mode, func(t *testing.T) {
			ar, aw := pipe(t)
			cr, _ := pipe(t)
			c := take(t, aw, cr)
			ctx := context.Background()
			until := time.Now().Add(time.Second)
			want := "deadline"
			switch mode {
			case "zero":
				until = time.Time{}
				want = "bounds"
			case "nil context":
				ctx = nil
				want = "bounds"
			case "expired":
				until = time.Now().Add(-time.Second)
			case "cancelled":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
				want = "cancelled"
			case "context deadline":
				var cancel context.CancelFunc
				ctx, cancel = context.WithDeadline(ctx, time.Now().Add(-time.Second))
				defer cancel()
			}
			outcome(t, c.Emit(ctx, until, []byte("ack")), want, false)
			got, err := io.ReadAll(ar)
			if err != nil || len(got) != 0 {
				t.Fatalf("preflight wrote: %x %v", got, err)
			}
			_, err = c.AwaitContinue(ctx, until)
			outcome(t, err, want, false)
			closed(t, cr)
		})
	}
}

// Fill an owned pipe/socket without depending on Go poller registration.
func fill(t *testing.T, f *os.File) {
	t.Helper()
	raw, err := f.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var nativeErr error
	err = raw.Control(func(fd uintptr) {
		if nativeErr = unix.SetNonblock(int(fd), true); nativeErr != nil {
			return
		}
		for {
			_, nativeErr = unix.Write(int(fd), make([]byte, maxFrame))
			if nativeErr != nil {
				return
			}
		}
	})
	if err != nil || !errors.Is(nativeErr, unix.EAGAIN) {
		t.Fatalf("fill %v %v", err, nativeErr)
	}
}

// A timer may expire between two reads of Err. Guard must classify one
// observation rather than combining the pre-expiry and post-expiry states.
type expiringContext struct {
	context.Context
	calls int
}

func (c *expiringContext) Err() error {
	c.calls++
	if c.calls == 1 {
		return nil
	}
	return context.DeadlineExceeded
}

func TestGuardSamplesContextDeadlineOnce(t *testing.T) {
	ctx := &expiringContext{Context: context.Background()}
	state := &channelState{stop: make(chan struct{})}
	until := time.Now().Add(time.Second)
	if got := state.guard(ctx, until); got != "" || ctx.calls != 1 {
		t.Fatalf("first guard = %q after %d Err calls", got, ctx.calls)
	}
	if got := state.guard(ctx, until); got != "deadline" || ctx.calls != 2 {
		t.Fatalf("second guard = %q after %d Err calls", got, ctx.calls)
	}
}

func TestBackpressureCancellationAndCloseJoin(t *testing.T) {
	for _, mode := range []string{"absolute", "context deadline", "cancel", "close"} {
		t.Run(mode, func(t *testing.T) {
			_, aw := pipe(t)
			cr, _ := pipe(t)
			fill(t, aw)
			c := take(t, aw, cr)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			until := time.Now().Add(time.Second)
			if mode == "absolute" {
				until = time.Now().Add(30 * time.Millisecond)
			}
			if mode == "context deadline" {
				var stop context.CancelFunc
				ctx, stop = context.WithTimeout(ctx, 30*time.Millisecond)
				defer stop()
			}
			ackResult := make(chan error, 1)
			contResult := make(chan error, 1)
			go func() { ackResult <- c.Emit(ctx, until, []byte("ack")) }()
			go func() { _, err := c.AwaitContinue(ctx, until); contResult <- err }()
			waitActive(t, c)
			outcome(t, c.Emit(ctx, until, []byte("duplicate")), "ack_used", true)
			_, err := c.AwaitContinue(ctx, until)
			outcome(t, err, "continue_used", false)
			want := "deadline"
			if mode == "cancel" {
				cancel()
				want = "cancelled"
			}
			if mode == "close" {
				if err := c.Close(); err != nil {
					t.Fatal(err)
				}
				want = "closed"
			}
			select {
			case err := <-ackResult:
				outcome(t, err, want, false)
			case <-time.After(time.Second):
				t.Fatal("ACK did not join")
			}
			select {
			case err := <-contResult:
				outcome(t, err, want, false)
			case <-time.After(time.Second):
				t.Fatal("continuation did not join")
			}
			closed(t, aw)
			closed(t, cr)
		})
	}
}

func waitActive(t *testing.T, c *Channels) {
	t.Helper()
	until := time.Now().Add(time.Second)
	for time.Now().Before(until) {
		c.state.mu.Lock()
		ready := c.state.ackUsed && c.state.contUsed
		c.state.mu.Unlock()
		if ready {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("operations did not start")
}

func TestLateWriteAndEOFNeverSucceed(t *testing.T) {
	for _, mode := range []string{"write", "eof", "ack_close"} {
		t.Run(mode, func(t *testing.T) {
			ar, aw := pipe(t)
			cr, cw := pipe(t)
			c := take(t, aw, cr)
			_, _ = cw.Write([]byte("continue"))
			_ = cw.Close()
			entered, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			c.state.afterIO = func(point string) {
				if point == mode {
					once.Do(func() { close(entered); <-release })
				}
			}
			until := time.Now().Add(100 * time.Millisecond)
			result := make(chan error, 1)
			go func() {
				if mode != "eof" {
					result <- c.Emit(context.Background(), until, []byte("ack"))
					return
				}
				got, err := c.AwaitContinue(context.Background(), until)
				if got != nil {
					result <- errors.New("late frame exposed")
					return
				}
				result <- err
			}()
			select {
			case <-entered:
			case err := <-result:
				t.Fatalf("operation never reached native result: %v", err)
			case <-time.After(time.Second):
				close(release)
				t.Fatal("operation did not reach test hook")
			}
			<-time.After(time.Until(until) + time.Millisecond)
			close(release)
			outcome(t, <-result, "deadline", mode != "eof")
			if mode != "eof" {
				got, err := io.ReadAll(ar)
				if err != nil || string(got) != "ack" {
					t.Fatalf("late ACK %q %v", got, err)
				}
				outcome(t, c.Emit(context.Background(), time.Now().Add(time.Second), []byte("retry")), "ack_used", true)
			}
		})
	}
}

func TestACKCloseFailureStaysUncertain(t *testing.T) {
	_, aw := pipe(t)
	c := take(t, aw, nil)
	c.state.afterIO = func(point string) {
		if point == "write" {
			// Inject a lost close result after closing the exact owner. No detached
			// fd is closed, and production has no hook.
			c.state.ack.once.Do(func() { _ = c.state.ack.file.Close(); c.state.ack.err = unix.EIO })
		}
	}
	outcome(t, c.Emit(context.Background(), time.Now().Add(time.Second), []byte("ack")), "ack_close", true)
	outcome(t, c.Emit(context.Background(), time.Now().Add(time.Second), []byte("retry")), "ack_used", true)
	outcome(t, c.Close(), "ack_close", true)
	outcome(t, c.Emit(context.Background(), time.Now().Add(time.Second), []byte("retry")), "closed", true)
}

func TestConcurrentOneShotAndClose(t *testing.T) {
	ar, aw := pipe(t)
	c := take(t, aw, nil)
	const callers = 16
	results := make(chan error, callers)
	var wg sync.WaitGroup
	for range callers {
		wg.Go(func() { results <- c.Emit(context.Background(), time.Now().Add(time.Second), []byte("ack")) })
	}
	wg.Wait()
	close(results)
	success := 0
	for err := range results {
		if err == nil {
			success++
		} else {
			outcome(t, err, "ack_used", true)
		}
	}
	if success != 1 {
		t.Fatalf("successful attempts %d", success)
	}
	got, err := io.ReadAll(ar)
	if err != nil || string(got) != "ack" {
		t.Fatalf("multiple frames %q %v", got, err)
	}
	for range callers {
		wg.Go(func() {
			if err := c.Close(); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	outcome(t, c.Emit(context.Background(), time.Now().Add(time.Second), []byte("retry")), "closed", true)
	_, err = c.AwaitContinue(context.Background(), time.Now().Add(time.Second))
	outcome(t, err, "closed", false)
}

func TestOptionalContinueAndCloseUnused(t *testing.T) {
	ar, aw := pipe(t)
	c := take(t, aw, nil)
	_, err := c.AwaitContinue(context.Background(), time.Now().Add(time.Second))
	outcome(t, err, "continue_missing", false)
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(ar)
	if err != nil || len(got) != 0 {
		t.Fatalf("close unused %x %v", got, err)
	}
	closed(t, aw)
}

// inheritedPipe returns descriptors exactly like an exec'd launcher hands them
// over: no FD_CLOEXEC, blocking.
func inheritedPipe(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	var fds [2]int
	if err := unix.Pipe(fds[:]); err != nil {
		t.Fatal(err)
	}
	for _, fd := range fds {
		if _, err := unix.FcntlInt(uintptr(fd), unix.F_SETFD, 0); err != nil {
			t.Fatal(err)
		}
	}
	r, w := os.NewFile(uintptr(fds[0]), "inherited-read"), os.NewFile(uintptr(fds[1]), "inherited-write")
	t.Cleanup(func() { _ = r.Close(); _ = w.Close() })
	return r, w
}

func descriptorState(t *testing.T, f *os.File) (fdFlags, statusFlags int) {
	t.Helper()
	raw, err := f.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var inner error
	if err = raw.Control(func(fd uintptr) {
		if fdFlags, inner = unix.FcntlInt(fd, unix.F_GETFD, 0); inner != nil {
			return
		}
		statusFlags, inner = unix.FcntlInt(fd, unix.F_GETFL, 0)
	}); err != nil || inner != nil {
		t.Fatal(err, inner)
	}
	return fdFlags, statusFlags
}

// Taking an inherited descriptor adds FD_CLOEXEC and O_NONBLOCK and changes
// nothing else, so no later exec.Command child (/bin/ps) inherits a transport.
func TestTakeAddsOnlyCloseOnExec(t *testing.T) {
	reqR, reqW := inheritedPipe(t)
	ackR, ackW := inheritedPipe(t)
	contR, contW := inheritedPipe(t)
	_, _, _ = reqW, ackR, contW
	type snap struct{ fd, status int }
	files := map[string]*os.File{"request": reqR, "ack": ackW, "continuation": contR}
	before := map[string]snap{}
	for name, f := range files {
		fd, st := descriptorState(t, f)
		if fd&unix.FD_CLOEXEC != 0 {
			t.Fatalf("%s fixture already close-on-exec", name)
		}
		before[name] = snap{fd, st}
	}
	req, err := TakeRequest(reqR)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = req.Close() })
	_ = take(t, ackW, contR)
	for name, f := range files {
		fd, st := descriptorState(t, f)
		if fd != before[name].fd|unix.FD_CLOEXEC {
			t.Errorf("%s F_GETFD = %#x, want %#x", name, fd, before[name].fd|unix.FD_CLOEXEC)
		}
		if st != before[name].status|unix.O_NONBLOCK {
			t.Errorf("%s F_GETFL = %#x, want %#x", name, st, before[name].status|unix.O_NONBLOCK)
		}
	}
}

func TestTakeSocketsAddOnlyCloseOnExec(t *testing.T) {
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, fd := range fds {
		if _, err := unix.FcntlInt(uintptr(fd), unix.F_SETFD, 0); err != nil {
			t.Fatal(err)
		}
	}
	a, b := os.NewFile(uintptr(fds[0]), "inherited-a"), os.NewFile(uintptr(fds[1]), "inherited-b")
	t.Cleanup(func() { _ = a.Close(); _ = b.Close() })
	fdBefore, stBefore := descriptorState(t, a)
	req, err := TakeRequest(a)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = req.Close() })
	fdAfter, stAfter := descriptorState(t, a)
	if fdAfter != fdBefore|unix.FD_CLOEXEC || stAfter != stBefore|unix.O_NONBLOCK {
		t.Fatalf("socket flags %#x/%#x from %#x/%#x", fdAfter, stAfter, fdBefore, stBefore)
	}
}

// A descriptor that cannot be configured (including its flag change) is refused
// by configure, which TakeRequest and Take run before any read.
func TestConfigureRefusesClosedDescriptor(t *testing.T) {
	r, w := pipe(t)
	_ = w
	o := &owned{file: r}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if err := configure(o, false); err == nil {
		t.Fatal("configure accepted a closed descriptor")
	}
}

// The release updater's classification of a channel failure, row for row the
// former boot case: unknown when nil, uncertain or with unconfirmed cleanup.
// A channel failure is never a refusal.
func TestFailureClassifiesForTheUpdater(t *testing.T) {
	var none *Failure
	for _, c := range []struct {
		name    string
		f       *Failure
		unknown bool
	}{
		{"certain", &Failure{Code: "helper_channels_input"}, false},
		{"uncertain", &Failure{Code: "helper_channels_ack_unknown", Uncertain: true}, true},
		{"cleanup", &Failure{Code: "helper_channels_cleanup", CleanupUnconfirmed: true}, true},
		{"typed-nil", none, true},
	} {
		if c.f.UpdaterUnknown() != c.unknown {
			t.Fatalf("%s: unknown %v", c.name, c.f.UpdaterUnknown())
		}
	}
	if _, refusal := any(&Failure{}).(interface {
		UpdaterRefusal() (string, string, bool)
	}); refusal {
		t.Fatal("a channel failure can be a refusal")
	}
}

func TestCopiedWrappersShareConsumptionAndClose(t *testing.T) {
	ar, aw := pipe(t)
	cr, cw := pipe(t)
	c := take(t, aw, cr)
	const callers = 16
	wrappers := make([]Channels, callers)
	for i := range wrappers {
		wrappers[i] = *c
	}
	ctx, until := context.Background(), time.Now().Add(time.Second)
	ack := []byte("exactly one ACK")
	ackResults := make(chan error, callers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range wrappers {
		wg.Go(func() { <-start; ackResults <- wrappers[i].Emit(ctx, until, ack) })
	}
	close(start)
	wg.Wait()
	close(ackResults)
	success := 0
	for err := range ackResults {
		if err == nil {
			success++
		} else {
			outcome(t, err, "ack_used", true)
		}
	}
	if success != 1 {
		t.Fatalf("successful ACK attempts: %d", success)
	}
	got, err := io.ReadAll(ar)
	if err != nil || !bytes.Equal(got, ack) {
		t.Fatalf("ACK bytes %q %v", got, err)
	}
	outcome(t, c.Emit(ctx, until, ack), "ack_used", true)

	cont := []byte("exactly one continuation")
	if _, err := cw.Write(cont); err != nil {
		t.Fatal(err)
	}
	_ = cw.Close()
	type result struct {
		frame []byte
		err   error
	}
	contResults := make(chan result, callers)
	start = make(chan struct{})
	for i := range wrappers {
		wg.Go(func() {
			<-start
			frame, err := wrappers[i].AwaitContinue(ctx, until)
			contResults <- result{frame, err}
		})
	}
	close(start)
	wg.Wait()
	close(contResults)
	success = 0
	for r := range contResults {
		if r.err == nil {
			success++
			if !bytes.Equal(r.frame, cont) {
				t.Fatalf("continuation %q", r.frame)
			}
		} else {
			outcome(t, r.err, "continue_used", false)
			if r.frame != nil {
				t.Fatal("duplicate continuation returned bytes")
			}
		}
	}
	if success != 1 {
		t.Fatalf("successful continuation attempts: %d", success)
	}
	_, err = c.AwaitContinue(ctx, until)
	outcome(t, err, "continue_used", false)
	for i := range wrappers {
		wg.Go(func() {
			if err := wrappers[i].Close(); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	for i := range wrappers {
		if err := wrappers[i].Close(); err != nil {
			t.Fatal(err)
		}
		outcome(t, wrappers[i].Emit(ctx, until, ack), "closed", true)
		frame, err := wrappers[i].AwaitContinue(ctx, until)
		outcome(t, err, "closed", false)
		if frame != nil {
			t.Fatal("closed wrapper returned bytes")
		}
	}
	closed(t, aw)
	closed(t, cr)
}

func TestCopiedCloseCancelsAndJoinsSharedOperations(t *testing.T) {
	_, aw := pipe(t)
	cr, _ := pipe(t)
	fill(t, aw)
	c := take(t, aw, cr)
	emitter, reader, closer := *c, *c, *c
	until := time.Now().Add(time.Second)
	ackResult, contResult := make(chan error, 1), make(chan error, 1)
	go func() { ackResult <- emitter.Emit(context.Background(), until, []byte("ack")) }()
	go func() { _, err := reader.AwaitContinue(context.Background(), until); contResult <- err }()
	waitActive(t, c)
	var wg sync.WaitGroup
	for _, wrapper := range []*Channels{c, &emitter, &reader, &closer} {
		wg.Go(func() {
			if err := wrapper.Close(); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	outcome(t, <-ackResult, "closed", false)
	outcome(t, <-contResult, "closed", false)
	closed(t, aw)
	closed(t, cr)
}

func TestNilAndZeroWrappersFailClosed(t *testing.T) {
	var nilChannels *Channels
	var zero Channels
	zeroCopy := zero
	for _, c := range []*Channels{nilChannels, &zero, &zeroCopy} {
		until := time.Now().Add(time.Second)
		outcome(t, c.Emit(context.Background(), until, []byte("ack")), "closed", false)
		frame, err := c.AwaitContinue(context.Background(), until)
		outcome(t, err, "closed", false)
		if frame != nil {
			t.Fatal("uninitialized wrapper returned bytes")
		}
		outcome(t, c.Close(), "closed", false)
	}
}

// This is a DECLARED FIXTURE ABI, matching the launcher's role layout only:
// fd3=request, fd4=ACK, fd5=BORROWED lease, fd6=continuation. Nothing here
// authenticates a production launch or selects a Go helper. Stdin/stdout/stderr
// are separate test coordination/diagnostics, never protocol authority.
const processFixtureEnv = "FAROL_HELPERCHANNELS_PROCESS_FIXTURE"

// Snapshots query offset without moving it. Byte transport never receives fd5.
// F_GETFD is compared within each process: inheritance may change descriptor
// flags, while flags/offset/flock of the shared open description must survive.
type processBorrowed struct {
	Device, Inode  uint64
	Mode           uint32
	Size, Offset   int64
	Flags, FDFlags int
}

func processBorrowedSnapshot(t *testing.T, fd int) processBorrowed {
	t.Helper()
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		t.Fatal("borrowed lease no longer open:", err)
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		t.Fatal("borrowed lease is not regular")
	}
	flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0)
	if err != nil {
		t.Fatal(err)
	}
	fdFlags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0)
	if err != nil {
		t.Fatal(err)
	}
	offset, err := unix.Seek(fd, 0, io.SeekCurrent)
	if err != nil {
		t.Fatal(err)
	}
	return processBorrowed{uint64(st.Dev), uint64(st.Ino), uint32(st.Mode), st.Size, offset, flags, fdFlags}
}

func processJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func processRequest(t *testing.T, dir string, lease processBorrowed) map[string]any {
	t.Helper()
	return map[string]any{
		"schema": "farol.installed-update/1", "action": "apply", "home": dir,
		"operationId": strings.Repeat("1", 32),
		"source":      map[string]any{"digest": strings.Repeat("2", 64), "version": "fixture-source", "buildId": strings.Repeat("3", 64)},
		"target":      map[string]any{"digest": strings.Repeat("4", 64), "version": "fixture-target", "buildId": strings.Repeat("5", 64)},
		"drain":       map[string]any{"status": "reconciled", "acceptedSource": strings.Repeat("3", 64), "acceptedTarget": strings.Repeat("5", 64)},
		"pid":         os.Getpid(), "processStart": "synthetic fixture parent start", "waitSeconds": 30, "relaunch": true,
		"installLocation": "shared",
		"predecessor": map[string]any{
			"kind": "confirmed_closed", "startedAt": "2026-10-16T12:00:00Z", "lastQuitSha256": strings.Repeat("6", 64),
			"stateIdentity": map[string]any{"device": "11", "inode": "12"},
		},
		"leaseIdentity": map[string]any{"device": fmt.Sprint(lease.Device), "inode": fmt.Sprint(lease.Inode)},
	}
}

func processFrame(request map[string]any, schema string) map[string]any {
	frame := make(map[string]any)
	for _, key := range []string{"operationId", "action", "source", "target", "pid", "processStart", "predecessor", "leaseIdentity"} {
		frame[key] = request[key]
	}
	frame["schema"] = schema
	return frame
}

type processTerminal struct {
	Mode                  string
	PID                   int
	ContinuationValidated bool
	ContinuationOutcome   string
	Before, After         processBorrowed
}

// The fresh test executable returns through testing.Main, then the parent must
// observe that exact exec.Cmd's successful Wait. A terminal JSON line alone is
// only a pre-return receipt, never a product Quit or helper-exit classification.
func TestProcessCompositionChild(t *testing.T) {
	mode := os.Getenv(processFixtureEnv)
	if mode == "" {
		return
	}
	if mode != "sealed" && mode != "withheld-eof" {
		t.Fatal("unknown fixture mode")
	}
	before := processBorrowedSnapshot(t, 5)
	input := os.NewFile(3, "fixture-request")
	ack := os.NewFile(4, "fixture-ack")
	continuation := os.NewFile(6, "fixture-continuation")
	r, err := TakeRequest(input)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Error(err)
		}
	})
	c, err := Take(ack, continuation)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := c.Close(); err != nil {
			t.Error(err)
		}
	})
	ctx := context.Background()
	until := time.Now().Add(2 * time.Second)
	fmt.Println("fixture:ready")
	request, err := r.Read(ctx, until)
	if err != nil {
		t.Fatal(err)
	}
	s, err := protocolapp.Binder{Parser: inputapp.NewRequests(nativeinput.JSONDecoder{}), Codec: nativeprotocol.JSONCodec{}}.Bind(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	frame, err := s.BuildHandoff(ctx, protocolapp.ClosedPredecessorReady, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Emit(ctx, until, frame); err != nil {
		t.Fatal(err)
	}
	wire, err := c.AwaitContinue(ctx, until)
	receipt := processTerminal{Mode: mode, PID: os.Getpid(), Before: before}
	if mode == "sealed" {
		if err != nil {
			t.Fatal(err)
		}
		if err := s.ValidateContinuation(ctx, wire); err != nil {
			t.Fatal(err)
		}
		receipt.ContinuationValidated = true
		receipt.ContinuationOutcome = "correlated"
	} else {
		outcome(t, err, "deadline", false)
		if wire != nil || time.Now().Before(until) {
			t.Fatal("unsealed continuation escaped its original deadline")
		}
		receipt.ContinuationOutcome = "helper_channels_deadline"
	}
	closed(t, input)
	closed(t, ack)
	closed(t, continuation)
	if after := processBorrowedSnapshot(t, 5); after != before {
		t.Fatalf("transport changed borrowed lease: before=%+v after=%+v", before, after)
	}
	fmt.Println("fixture:transport-returned")
	// Keep this exact child alive for the parent's live lock witness and late
	// write. Poll bounds test-only stdin without reconfiguring any role handle.
	processAwaitSignal(t)
	fresh := time.Now().Add(time.Second)
	wire, err = r.Read(ctx, fresh)
	outcome(t, err, "request_used", false)
	if wire != nil {
		t.Fatal("consumed request exposed bytes")
	}
	outcome(t, c.Emit(ctx, fresh, frame), "ack_used", true)
	wire, err = c.AwaitContinue(ctx, fresh)
	outcome(t, err, "continue_used", false)
	if wire != nil {
		t.Fatal("late continuation revived a consumed attempt")
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	receipt.After = processBorrowedSnapshot(t, 5)
	if receipt.After != before {
		t.Fatalf("cleanup changed borrowed lease: before=%+v after=%+v", before, receipt.After)
	}
	fmt.Printf("fixture:terminal %s\n", processJSON(t, receipt))
}

func processAwaitSignal(t *testing.T) {
	t.Helper()
	until := time.Now().Add(5 * time.Second)
	for time.Now().Before(until) {
		poll := []unix.PollFd{{Fd: 0, Events: unix.POLLIN}}
		n, err := unix.Poll(poll, int(max(time.Until(until).Milliseconds(), 1)))
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil || n != 1 || poll[0].Revents&unix.POLLIN == 0 {
			t.Fatalf("fixture signal unavailable: n=%d err=%v events=%x", n, err, poll[0].Revents)
		}
		var b [1]byte
		n, err = unix.Read(0, b[:])
		if err != nil || n != 1 || b[0] != 'x' {
			t.Fatalf("fixture signal invalid: n=%d err=%v", n, err)
		}
		return
	}
	t.Fatal("fixture signal deadline")
}

// Non-file writers make os/exec own stdout/stderr copying. Cmd.Wait joins both
// producers; events only coordinate the fixture and cannot authorize a handoff.
type processCapture struct {
	file    *os.File
	data    bytes.Buffer
	pending string
	events  chan string
}

func (w *processCapture) Write(p []byte) (int, error) {
	if w.data.Len()+len(p) > 64*1024 {
		return 0, errors.New("fixture diagnostic bound")
	}
	n, err := w.file.Write(p)
	w.data.Write(p[:n])
	w.pending += string(p[:n])
	for {
		line, rest, ok := strings.Cut(w.pending, "\n")
		if !ok {
			break
		}
		w.pending = rest
		if strings.HasPrefix(line, "fixture:") {
			select {
			case w.events <- line:
			default:
				return n, errors.New("fixture event bound")
			}
		}
	}
	return n, err
}

type processFixture struct {
	t      *testing.T
	dir    string
	files  []*os.File
	cmd    *exec.Cmd
	stdout *processCapture
	stderr *processCapture

	request      *os.File
	ack          *os.File
	continuation *os.File
	signal       *os.File
	lease        *os.File
	probe        *os.File

	done    chan struct{}
	waitErr error
	started time.Time
	killed  bool
}

func (f *processFixture) keep(file *os.File) *os.File {
	f.files = append(f.files, file)
	return file
}

func (f *processFixture) pipe() (*os.File, *os.File) {
	f.t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		f.t.Fatal(err)
	}
	return f.keep(r), f.keep(w)
}

func (f *processFixture) capture(name string) *processCapture {
	f.t.Helper()
	file, err := os.OpenFile(filepath.Join(f.dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		f.t.Fatal(err)
	}
	return &processCapture{file: f.keep(file), events: make(chan string, 8)}
}

func newProcessFixture(t *testing.T, mode string) *processFixture {
	t.Helper()
	// Deliberately not t.TempDir: failed, skipped or unknown state must survive.
	// Empty base preserves this host's physical macOS TMPDIR.
	dir, err := os.MkdirTemp("", "farol-helperchannels-process-")
	if err != nil {
		t.Fatal(err)
	}
	f := &processFixture{t: t, dir: dir}
	t.Log("retained process fixture:", dir)
	t.Cleanup(f.cleanup)
	f.lease, err = os.OpenFile(filepath.Join(dir, "borrowed-lease"), os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		t.Fatal(err)
	}
	f.keep(f.lease)
	if _, err := f.lease.WriteString("borrowed fixture lease must survive"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.lease.Seek(7, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	if err := unix.Flock(int(f.lease.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		if errors.Is(err, unix.ENOTSUP) {
			t.Skip("fixture filesystem does not support flock; retained:", dir)
		}
		t.Fatal(err)
	}
	// Open again, never dup: this description must contend with the inherited
	// parent's description rather than merely aliasing its existing lock.
	f.probe, err = os.OpenFile(f.lease.Name(), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.keep(f.probe)
	f.contended()
	requestChild, requestParent := f.pipe()
	ackParent, ackChild := f.pipe()
	continuationChild, continuationParent := f.pipe()
	signalChild, signalParent := f.pipe()
	f.request, f.ack, f.continuation, f.signal = requestParent, ackParent, continuationParent, signalParent
	f.stdout, f.stderr = f.capture("stdout.log"), f.capture("stderr.log")
	f.cmd = exec.Command(os.Args[0], "-test.run=^TestProcessCompositionChild$", "-test.v", "-test.timeout=15s")
	f.cmd.Env = []string{processFixtureEnv + "=" + mode, "TMPDIR=" + os.TempDir()}
	f.cmd.Dir = dir
	f.cmd.Stdin, f.cmd.Stdout, f.cmd.Stderr = signalChild, f.stdout, f.stderr
	// Each owned role is a newly constructed pipe end. No dup/wrapper alias
	// is retained after Start; only fd5 intentionally shares a description.
	f.cmd.ExtraFiles = []*os.File{requestChild, ackChild, f.lease, continuationChild}
	f.cmd.WaitDelay = 2 * time.Second
	f.started = time.Now()
	if err := f.cmd.Start(); err != nil {
		t.Fatal("fixture start:", err)
	}
	f.done = make(chan struct{})
	go func() { f.waitErr = f.cmd.Wait(); close(f.done) }()
	for _, file := range []*os.File{requestChild, ackChild, continuationChild, signalChild} {
		if err := file.Close(); err != nil {
			t.Fatal("parent inherited-end close:", err)
		}
	}
	// Drop Go references as well as closing the parent's inherited pipe ends.
	f.cmd.ExtraFiles = nil
	return f
}

func (f *processFixture) contended() {
	f.t.Helper()
	err := unix.Flock(int(f.probe.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	if !errors.Is(err, unix.EWOULDBLOCK) && !errors.Is(err, unix.EAGAIN) {
		f.t.Fatalf("separate-description lease contention lost: %v", err)
	}
}

func (f *processFixture) event(want string) {
	f.t.Helper()
	timer := time.NewTimer(8 * time.Second)
	defer timer.Stop()
	for {
		select {
		case line := <-f.stdout.events:
			if line == want {
				return
			}
		case <-f.done:
			// A fast exit may race delivery to this select; consume buffered
			// events before classifying it as an absent progress receipt.
			for len(f.stdout.events) > 0 {
				if <-f.stdout.events == want {
					return
				}
			}
			f.t.Fatalf("child exited before %s: %v; retained %s", want, f.waitErr, f.dir)
		case <-timer.C:
			f.t.Fatalf("child did not reach %s; retained %s", want, f.dir)
		}
	}
}

func processSend(t *testing.T, file *os.File, data []byte, seal bool) {
	t.Helper()
	if err := file.SetWriteDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if n, err := file.Write(data); err != nil || n != len(data) {
		t.Fatalf("fixture send n=%d want=%d err=%v", n, len(data), err)
	}
	if seal {
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func (f *processFixture) await() {
	f.t.Helper()
	select {
	case <-f.done:
		if f.waitErr != nil || f.cmd.ProcessState == nil || !f.cmd.ProcessState.Success() {
			f.t.Fatalf("same-child Wait failed: %v; retained %s", f.waitErr, f.dir)
		}
		f.t.Logf("same-child pid=%d exit=%d stdout/stderr joined elapsed=%s", f.cmd.Process.Pid, f.cmd.ProcessState.ExitCode(), time.Since(f.started))
	case <-time.After(8 * time.Second):
		f.t.Fatal("same-child Wait deadline; cleanup will retain its abnormal receipt:", f.dir)
	}
}

func (f *processFixture) cleanup() {
	state := "not_started"
	if f.done != nil {
		select {
		case <-f.done:
		default:
			// Only the exact newly created fixture process through its retained
			// handle. A kill is explicit failure, never drained product Quit.
			f.killed = true
			err := f.cmd.Process.Kill()
			f.t.Errorf("abnormal fixture cleanup: Kill pid=%d err=%v; retained %s", f.cmd.Process.Pid, err, f.dir)
		}
		select {
		case <-f.done:
			exit := "unknown"
			if f.cmd.ProcessState != nil {
				exit = fmt.Sprint(f.cmd.ProcessState.ExitCode())
			} else {
				f.t.Error("fixture ProcessState unknown; retained:", f.dir)
			}
			joined := "unknown"
			if f.waitErr == nil {
				joined = "true"
			}
			state = fmt.Sprintf("wait_observed pid=%d exit=%s err=%v stdout_stderr_joined=%s killed=%t elapsed=%s", f.cmd.Process.Pid, exit, f.waitErr, joined, f.killed, time.Since(f.started))
		case <-time.After(5 * time.Second):
			state = "wait_unknown stdout_stderr_joined=unknown"
			f.t.Error("fixture terminal state unknown; retained:", f.dir)
		}
	}
	if !strings.HasPrefix(state, "wait_unknown") {
		for _, file := range f.files {
			if err := file.Close(); err != nil && !errors.Is(err, os.ErrClosed) {
				f.t.Error("fixture close:", err)
			}
		}
	} // Unknown producers keep their diagnostic handles and retained state.
	receipt := fmt.Sprintf("%s\ntest_failed=%t test_skipped=%t\n", state, f.t.Failed(), f.t.Skipped())
	if err := os.WriteFile(filepath.Join(f.dir, "parent-terminal.txt"), []byte(receipt), 0600); err != nil {
		f.t.Error(err)
	}
	f.t.Log(strings.TrimSpace(receipt))
}

func TestProcessCompositionInheritedHandshake(t *testing.T) {
	for _, mode := range []string{"sealed", "withheld-eof"} {
		t.Run(mode, func(t *testing.T) {
			f := newProcessFixture(t, mode)
			before := processBorrowedSnapshot(t, int(f.lease.Fd()))
			request := processRequest(t, f.dir, before)
			f.event("fixture:ready")
			processSend(t, f.request, processJSON(t, request), true)
			if err := f.ack.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
				t.Fatal(err)
			}
			ack, err := io.ReadAll(io.LimitReader(f.ack, maxFrame+1))
			if err != nil || len(ack) < 1 || len(ack) > maxFrame || ack[len(ack)-1] != '\n' {
				t.Fatalf("bounded ACK+EOF len=%d err=%v", len(ack), err)
			}
			var got, want map[string]any
			expected := processFrame(request, protocolapp.HandoffSchema)
			expected["phase"] = protocolapp.ClosedPredecessorReady
			if err := json.Unmarshal(ack, &got); err != nil {
				t.Fatal("not one ACK object:", err)
			}
			if err := json.Unmarshal(processJSON(t, expected), &want); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatal("ACK does not match the captured request")
			}
			continuation := processJSON(t, processFrame(request, protocolapp.ContinueSchema))
			processSend(t, f.continuation, continuation, mode == "sealed")
			f.event("fixture:transport-returned")
			if after := processBorrowedSnapshot(t, int(f.lease.Fd())); after != before {
				t.Fatalf("live child changed shared borrowed description: before=%+v after=%+v", before, after)
			}
			f.contended()
			if mode == "withheld-eof" {
				// The child has consumed and closed the original attempt. Its
				// valid bytes lacked EOF; late payload+EOF cannot grant admission.
				if err := f.continuation.SetWriteDeadline(time.Now().Add(time.Second)); err != nil {
					t.Fatal(err)
				}
				n, err := f.continuation.Write(continuation)
				if n != 0 || !errors.Is(err, unix.EPIPE) {
					t.Fatalf("late continuation write n=%d err=%v", n, err)
				}
				if err := f.continuation.Close(); err != nil {
					t.Fatal(err)
				}
			}
			processSend(t, f.signal, []byte("x"), true)
			f.await() // Wait also joins os/exec's stdout/stderr producers.
			if f.stderr.data.Len() != 0 {
				t.Fatalf("child stderr retained: %s", f.stderr.data.String())
			}
			var terminal processTerminal
			count := 0
			scanner := bufio.NewScanner(bytes.NewReader(f.stdout.data.Bytes()))
			for scanner.Scan() {
				if raw, ok := strings.CutPrefix(scanner.Text(), "fixture:terminal "); ok {
					count++
					if err := json.Unmarshal([]byte(raw), &terminal); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := scanner.Err(); err != nil {
				t.Fatal(err)
			}
			wantOutcome := "correlated"
			if mode == "withheld-eof" {
				wantOutcome = "helper_channels_deadline"
			}
			if count != 1 || terminal.Mode != mode || terminal.PID != f.cmd.Process.Pid || terminal.ContinuationValidated != (mode == "sealed") || terminal.ContinuationOutcome != wantOutcome || terminal.Before != terminal.After {
				t.Fatalf("incomplete child receipt: count=%d %+v", count, terminal)
			}
			childLease := terminal.Before
			childLease.FDFlags = before.FDFlags // Descriptor flags are process-local.
			if childLease != before || processBorrowedSnapshot(t, int(f.lease.Fd())) != before {
				t.Fatal("borrowed lease flags/offset/identity changed across inheritance")
			}
			f.contended()
			content, err := os.ReadFile(f.lease.Name())
			if err != nil || string(content) != "borrowed fixture lease must survive" {
				t.Fatalf("borrowed lease contents changed: %v", err)
			}
			if err := f.lease.Close(); err != nil {
				t.Fatal(err)
			}
			// Calibrate the witness after the same child was reaped and the
			// parent's last alias closed: the independent description now wins.
			if err := unix.Flock(int(f.probe.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
				t.Fatal("lease did not release after actual terminal return:", err)
			}
		})
	}
}

func TestPartialBackpressuredSocketWriteIsUncertain(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("needs the Linux Unix-stream send-buffer allocation")
	}
	a, peer := socketPair(t, unix.SOCK_STREAM)
	raw, _ := a.SyscallConn()
	var nativeErr error
	if err := raw.Control(func(fd uintptr) {
		nativeErr = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_SNDBUF, 1024)
	}); err != nil || nativeErr != nil {
		t.Fatalf("send buffer %v %v", err, nativeErr)
	}
	// Occupy one Linux Unix-stream send-buffer allocation. The remaining space
	// admits part of the 4096-byte ACK, then backpressures until its deadline.
	if _, err := a.Write([]byte{'p'}); err != nil {
		t.Fatal(err)
	}
	c := take(t, a, nil)
	frame := bytes.Repeat([]byte{'a'}, maxFrame)
	outcome(t, c.Emit(context.Background(), time.Now().Add(30*time.Millisecond), frame), "deadline", true)
	got, err := io.ReadAll(peer)
	if err != nil || len(got) <= 1 || len(got) >= maxFrame+1 || !bytes.Equal(got[1:], frame[:len(got)-1]) {
		t.Fatalf("expected partial ACK, got len=%d %v", len(got), err)
	}
	outcome(t, c.Emit(context.Background(), time.Now().Add(time.Second), frame), "ack_used", true)
}

func TestEmitSnapshotsCallerBytesBeforePartialWrite(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("needs the Linux Unix-stream send-buffer allocation")
	}
	a, peer := socketPair(t, unix.SOCK_STREAM)
	raw, _ := a.SyscallConn()
	var nativeErr error
	if err := raw.Control(func(fd uintptr) { nativeErr = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_SNDBUF, 1024) }); err != nil || nativeErr != nil {
		t.Fatalf("send buffer %v %v", err, nativeErr)
	}
	if _, err := a.Write([]byte{'p'}); err != nil {
		t.Fatal(err)
	}
	c := take(t, a, nil)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	c.state.afterIO = func(point string) {
		if point == "write" {
			once.Do(func() { close(entered); <-release })
		}
	}
	frame := bytes.Repeat([]byte{'a'}, maxFrame)
	want := append([]byte{'p'}, frame...)
	emitResult := make(chan error, 1)
	go func() { emitResult <- c.Emit(context.Background(), time.Now().Add(time.Second), frame) }()
	select {
	case <-entered:
	case err := <-emitResult:
		t.Fatalf("no initial partial write: %v", err)
	case <-time.After(time.Second):
		close(release)
		t.Fatal("write did not start")
	}
	// Initial capture completed before the native write/hook. Reuse is now safe
	// and must not replace bytes in the later backpressured chunks.
	for i := range frame {
		frame[i] = 'b'
	}
	type readResult struct {
		data []byte
		err  error
	}
	readDone := make(chan readResult, 1)
	go func() { data, err := io.ReadAll(peer); readDone <- readResult{data, err} }()
	close(release)
	if err := <-emitResult; err != nil {
		t.Fatal(err)
	}
	r := <-readDone
	if r.err != nil || !bytes.Equal(r.data, want) {
		t.Fatalf("snapshot mismatch len=%d %v", len(r.data), r.err)
	}
}
