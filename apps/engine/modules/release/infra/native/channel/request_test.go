package channel

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

type requestResult struct {
	data []byte
	err  error
}

func requestFailed(t *testing.T, result requestResult, code string) {
	t.Helper()
	outcome(t, result.err, "request_"+code, false)
	if result.data != nil {
		t.Fatalf("failed request exposed %d bytes", len(result.data))
	}
}

func receiveRequest(t *testing.T, result <-chan requestResult) requestResult {
	t.Helper()
	select {
	case got := <-result:
		return got
	case <-time.After(time.Second):
		t.Fatal("request read did not join")
		return requestResult{}
	}
}

func TestRequestGuardSamplesContextDeadlineOnce(t *testing.T) {
	ctx := &expiringContext{Context: context.Background()}
	state := &requestState{stop: make(chan struct{})}
	until := time.Now().Add(time.Second)
	if got := state.guard(ctx, until); got != "" || ctx.calls != 1 {
		t.Fatalf("first guard = %q after %d Err calls", got, ctx.calls)
	}
	if got := state.guard(ctx, until); got != "deadline" || ctx.calls != 2 {
		t.Fatalf("second guard = %q after %d Err calls", got, ctx.calls)
	}
}

func TestRequestNilAndZeroFailClosed(t *testing.T) {
	var missing *Request
	var zero Request
	copy := zero
	for _, r := range []*Request{missing, &zero, &copy} {
		data, err := r.Read(context.Background(), time.Now().Add(time.Second))
		requestFailed(t, requestResult{data, err}, "closed")
		outcome(t, r.Close(), "request_closed", false)
	}
}

func TestRequestInvalidReadConsumesAttempt(t *testing.T) {
	for _, mode := range []string{"nil context", "zero deadline", "expired", "cancelled", "context expired"} {
		t.Run(mode, func(t *testing.T) {
			input, producer := pipe(t)
			r := takeRequest(t, input)
			copy := *r
			if _, err := producer.Write([]byte("ready")); err != nil {
				t.Fatal(err)
			}
			if err := producer.Close(); err != nil {
				t.Fatal(err)
			}
			ctx := context.Background()
			until := time.Now().Add(time.Second)
			want := "deadline"
			switch mode {
			case "nil context":
				ctx, want = nil, "bounds"
			case "zero deadline":
				until, want = time.Time{}, "bounds"
			case "expired":
				until = time.Now().Add(-time.Second)
			case "cancelled":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
				want = "cancelled"
			case "context expired":
				var cancel context.CancelFunc
				ctx, cancel = context.WithDeadline(ctx, time.Now().Add(-time.Second))
				defer cancel()
			}
			calls := 0
			r.state.beforeIO = func() { calls++ }
			data, err := r.Read(ctx, until)
			requestFailed(t, requestResult{data, err}, want)
			if calls != 0 {
				t.Fatal("invalid read reached native IO")
			}
			closed(t, input)
			data, err = copy.Read(context.Background(), time.Now().Add(time.Second))
			requestFailed(t, requestResult{data, err}, "used")
		})
	}
}

func TestRequestCopiesShareOneAttempt(t *testing.T) {
	input, producer := pipe(t)
	r := takeRequest(t, input)
	want := []byte{0, 0xff, '{', '\n'}
	if _, err := producer.Write(want); err != nil {
		t.Fatal(err)
	}
	if err := producer.Close(); err != nil {
		t.Fatal(err)
	}
	const callers = 16
	wrappers := make([]Request, callers)
	for i := range wrappers {
		wrappers[i] = *r
	}
	start := make(chan struct{})
	results := make(chan requestResult, callers)
	until := time.Now().Add(time.Second)
	var wg sync.WaitGroup
	for i := range wrappers {
		wg.Go(func() {
			<-start
			data, err := wrappers[i].Read(context.Background(), until)
			results <- requestResult{data, err}
		})
	}
	close(start)
	wg.Wait()
	close(results)
	successes := 0
	for got := range results {
		if got.err != nil {
			requestFailed(t, got, "used")
			continue
		}
		successes++
		if !bytes.Equal(got.data, want) {
			t.Fatalf("request bytes %x", got.data)
		}
	}
	if successes != 1 {
		t.Fatalf("successful reads: %d", successes)
	}
	for i := range wrappers {
		wg.Go(func() {
			if err := wrappers[i].Close(); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	closed(t, input)
	for i := range wrappers {
		data, err := wrappers[i].Read(context.Background(), time.Now().Add(time.Second))
		requestFailed(t, requestResult{data, err}, "closed")
		if err := wrappers[i].Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRequestCloseFailureDiscardsCompleteBytes(t *testing.T) {
	input, producer := pipe(t)
	r := takeRequest(t, input)
	if _, err := producer.Write([]byte("complete")); err != nil {
		t.Fatal(err)
	}
	if err := producer.Close(); err != nil {
		t.Fatal(err)
	}
	r.state.afterIO = func(point string) {
		if point == "eof" {
			// Lost close receipt after closing the exact owner. No fd-number
			// cleanup or production injection surface is involved.
			r.state.input.once.Do(func() {
				_ = r.state.input.file.Close()
				r.state.input.err = unix.EIO
			})
		}
	}
	data, err := r.Read(context.Background(), time.Now().Add(time.Second))
	requestFailed(t, requestResult{data, err}, "close")
	closed(t, input)
	data, err = r.Read(context.Background(), time.Now().Add(time.Second))
	requestFailed(t, requestResult{data, err}, "used")
	for range 2 {
		outcome(t, r.Close(), "request_close", false)
	}
}

// Fresh, uniquely owned native pipes/socketpairs exercise this host's byte IO.
// They do not qualify helper launch, admission, custody, CLI selection or effects.
func requestStream(t *testing.T, kind string) (*os.File, *os.File) {
	t.Helper()
	if kind == "pipe" {
		return pipe(t)
	}
	return socketPair(t, unix.SOCK_STREAM)
}

func takeRequest(t *testing.T, file *os.File) *Request {
	t.Helper()
	r, err := TakeRequest(file)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return r
}

// Feed concurrently: a fresh host stream may hold fewer than 8193 bytes. The
// test producer also uses bounded native IO and is always joined by cleanup.
func feedRequest(t *testing.T, producer *os.File, data []byte, seal bool) func() {
	t.Helper()
	raw, err := producer.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var nativeErr error
	if err := raw.Control(func(fd uintptr) { nativeErr = unix.SetNonblock(int(fd), true) }); err != nil || nativeErr != nil {
		t.Fatalf("configure test producer %v %v", err, nativeErr)
	}
	done, stop := make(chan struct{}), make(chan struct{})
	var writeErr error
	go func() {
		defer close(done)
		until := time.Now().Add(time.Second)
		for offset := 0; offset < len(data); {
			var n int
			var nativeErr error
			err := raw.Control(func(fd uintptr) { n, nativeErr = unix.Write(int(fd), data[offset:]) })
			if err != nil {
				writeErr = err
				return
			}
			if nativeErr != nil && !retryable(nativeErr) {
				writeErr = nativeErr
				return
			}
			if n > 0 {
				offset += n
				continue
			}
			if !time.Now().Before(until) {
				writeErr = context.DeadlineExceeded
				return
			}
			select {
			case <-stop:
				return
			case <-time.After(time.Millisecond):
			}
		}
		if seal {
			writeErr = producer.Close()
		}
	}()
	t.Cleanup(func() { close(stop); <-done })
	return func() {
		t.Helper()
		<-done
		if writeErr != nil {
			t.Fatalf("feed request %v", writeErr)
		}
	}
}

func TestRequestNativeBoundsAndEOF(t *testing.T) {
	for _, kind := range []string{"pipe", "socket"} {
		for _, size := range []int{0, 1, 4097, 8192, 8193} {
			t.Run(kind+"/"+strconv.Itoa(size), func(t *testing.T) {
				input, producer := requestStream(t, kind)
				r := takeRequest(t, input)
				want := bytes.Repeat([]byte{0xff}, size)
				join := feedRequest(t, producer, want, true)
				data, err := r.Read(context.Background(), time.Now().Add(time.Second))
				join()
				switch size {
				case 0:
					requestFailed(t, requestResult{data, err}, "empty")
				case 8193:
					requestFailed(t, requestResult{data, err}, "size")
				default:
					if err != nil || !bytes.Equal(data, want) {
						t.Fatalf("request len=%d err=%v", len(data), err)
					}
				}
				closed(t, input)
				data, err = r.Read(context.Background(), time.Now().Add(time.Second))
				requestFailed(t, requestResult{data, err}, "used")
			})
		}
	}
}

func TestRequestNativeWithheldEOFAndOverflow(t *testing.T) {
	for _, kind := range []string{"pipe", "socket"} {
		for _, size := range []int{0, 8192, 8193} {
			t.Run(kind+"/"+strconv.Itoa(size), func(t *testing.T) {
				input, producer := requestStream(t, kind)
				r := takeRequest(t, input)
				join := feedRequest(t, producer, bytes.Repeat([]byte{'x'}, size), false)
				start := time.Now()
				until := start.Add(40 * time.Millisecond)
				data, err := r.Read(context.Background(), until)
				join()
				want := "deadline"
				if size > 8192 {
					want = "size"
				} else if time.Now().Before(until) {
					t.Fatal("accepted missing EOF before the boundary")
				}
				requestFailed(t, requestResult{data, err}, want)
				if time.Since(start) > time.Second {
					t.Fatal("native read was not bounded")
				}
				closed(t, input)
				data, err = r.Read(context.Background(), time.Now().Add(time.Second))
				requestFailed(t, requestResult{data, err}, "used")
			})
		}
	}
}

func TestRequestNativeRejectsAndConsumesDescriptors(t *testing.T) {
	t.Run("nil", func(t *testing.T) {
		r, err := TakeRequest(nil)
		outcome(t, err, "request_required", false)
		if r != nil {
			t.Fatal("nil descriptor produced an owner")
		}
	})
	for _, mode := range []string{"write pipe", "regular", "directory", "closed", "datagram", "seqpacket"} {
		t.Run(mode, func(t *testing.T) {
			var file *os.File
			var name string
			switch mode {
			case "write pipe":
				_, file = pipe(t)
			case "regular":
				var err error
				file, err = os.CreateTemp(t.TempDir(), "request-private-name")
				if err != nil {
					t.Fatal(err)
				}
				name = file.Name()
				if _, err := file.WriteString("preserve"); err != nil {
					t.Fatal(err)
				}
			case "directory":
				var err error
				file, err = os.Open(t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
			case "closed":
				file, _ = pipe(t)
				if err := file.Close(); err != nil {
					t.Fatal(err)
				}
			case "datagram":
				file, _ = socketPair(t, unix.SOCK_DGRAM)
			case "seqpacket":
				file, _ = socketPair(t, unix.SOCK_SEQPACKET)
			}
			r, err := TakeRequest(file)
			outcome(t, err, "request_channel", mode == "closed")
			if err.Error() != "helper_channels_request_channel" || r != nil {
				t.Fatalf("unclassified result %v %v", r, err)
			}
			closed(t, file)
			if name != "" {
				data, err := os.ReadFile(name)
				if err != nil || string(data) != "preserve" {
					t.Fatalf("regular file changed: %q %v", data, err)
				}
			}
		})
	}
}

func TestRequestNativeConfiguresOnlyOwnedStream(t *testing.T) {
	for _, kind := range []string{"pipe", "socket"} {
		t.Run(kind, func(t *testing.T) {
			input, producer := requestStream(t, kind)
			raw, err := input.SyscallConn()
			if err != nil {
				t.Fatal(err)
			}
			if kind == "socket" {
				var setErr error
				err := raw.Control(func(fd uintptr) {
					setErr = unix.SetsockoptLinger(int(fd), unix.SOL_SOCKET, unix.SO_LINGER, &unix.Linger{Onoff: 1, Linger: 30})
				})
				if err != nil || setErr != nil {
					t.Fatalf("set linger %v %v", err, setErr)
				}
			}
			r := takeRequest(t, input)
			var flags int
			var nativeErr error
			err = raw.Control(func(fd uintptr) {
				flags, nativeErr = unix.FcntlInt(fd, unix.F_GETFL, 0)
				if nativeErr == nil && kind == "socket" {
					var linger *unix.Linger
					linger, nativeErr = unix.GetsockoptLinger(int(fd), unix.SOL_SOCKET, unix.SO_LINGER)
					if nativeErr == nil && linger.Onoff != 0 {
						nativeErr = unix.EINVAL
					}
				}
			})
			if err != nil || nativeErr != nil || flags&unix.O_NONBLOCK == 0 {
				t.Fatalf("nonblocking/linger configuration %x %v %v", flags, err, nativeErr)
			}
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
			closed(t, input)
			if _, err := producer.Stat(); err != nil {
				t.Fatalf("peer was closed: %v", err)
			}
			data, err := r.Read(context.Background(), time.Now().Add(time.Second))
			requestFailed(t, requestResult{data, err}, "closed")
		})
	}
}

func TestRequestNativeCancellationAndClose(t *testing.T) {
	for _, kind := range []string{"pipe", "socket"} {
		for _, mode := range []string{"cancel", "context deadline", "close"} {
			t.Run(kind+"/"+mode, func(t *testing.T) {
				input, producer := requestStream(t, kind)
				r := takeRequest(t, input)
				copy := *r
				if _, err := producer.Write([]byte("partial")); err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				if mode == "context deadline" {
					var stop context.CancelFunc
					ctx, stop = context.WithTimeout(ctx, 80*time.Millisecond)
					defer stop()
				}
				entered := make(chan struct{})
				var once sync.Once
				r.state.afterIO = func(point string) {
					if point == "read" {
						once.Do(func() { close(entered) })
					}
				}
				results := make(chan requestResult, 1)
				go func() {
					data, err := r.Read(ctx, time.Now().Add(time.Second))
					results <- requestResult{data, err}
				}()
				select {
				case <-entered:
				case <-time.After(time.Second):
					t.Fatal("native read did not start")
				}
				data, err := copy.Read(context.Background(), time.Now().Add(time.Second))
				requestFailed(t, requestResult{data, err}, "used")
				want := "deadline"
				if mode == "cancel" {
					cancel()
					want = "cancelled"
				}
				if mode == "close" {
					var wg sync.WaitGroup
					for range 16 {
						wg.Go(func() {
							if err := copy.Close(); err != nil {
								t.Error(err)
							}
						})
					}
					wg.Wait()
					want = "closed"
				}
				requestFailed(t, receiveRequest(t, results), want)
				closed(t, input)
				data, err = copy.Read(context.Background(), time.Now().Add(time.Second))
				if mode == "close" {
					requestFailed(t, requestResult{data, err}, "closed")
				} else {
					requestFailed(t, requestResult{data, err}, "used")
				}
			})
		}
	}
}

// A context whose timer delivery is withheld models a delayed timer goroutine.
// Boundary checks must use Deadline even while Done/Err have not changed.
type requestDelayedDeadline struct {
	context.Context
	until time.Time
}

func (c requestDelayedDeadline) Deadline() (time.Time, bool) { return c.until, true }

func TestRequestNativeLateResultsAndPreIOBoundary(t *testing.T) {
	for _, boundary := range []string{"absolute", "context", "cancel"} {
		for _, point := range []string{"before", "read", "eof", "close"} {
			t.Run(boundary+"/"+point, func(t *testing.T) {
				input, producer := pipe(t)
				r := takeRequest(t, input)
				if _, err := producer.Write([]byte("ready")); err != nil {
					t.Fatal(err)
				}
				if err := producer.Close(); err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				deadline := time.Now().Add(60 * time.Millisecond)
				until := deadline
				if boundary != "absolute" {
					until = time.Now().Add(time.Second)
				}
				if boundary == "context" {
					ctx = requestDelayedDeadline{context.Background(), deadline}
				}
				entered, release := make(chan struct{}), make(chan struct{})
				var releaseOnce, hookOnce sync.Once
				unblock := func() { releaseOnce.Do(func() { close(release) }) }
				defer unblock()
				block := func() { hookOnce.Do(func() { close(entered); <-release }) }
				if point == "before" {
					r.state.beforeIO = block
				} else {
					r.state.afterIO = func(got string) {
						if got == point {
							block()
						}
					}
				}
				nativeResults := 0
				if point == "before" {
					r.state.afterIO = func(got string) {
						if got != "close" {
							nativeResults++
						}
					}
				}
				results := make(chan requestResult, 1)
				go func() {
					data, err := r.Read(ctx, until)
					results <- requestResult{data, err}
				}()
				select {
				case <-entered:
				case got := <-results:
					t.Fatalf("missed native boundary: %v", got.err)
				case <-time.After(time.Second):
					t.Fatal("native boundary not reached")
				}
				want := "deadline"
				if boundary == "cancel" {
					cancel()
					want = "cancelled"
				} else {
					time.Sleep(max(time.Until(deadline), 0) + time.Millisecond)
				}
				unblock()
				requestFailed(t, receiveRequest(t, results), want)
				if point == "before" && nativeResults != 0 {
					t.Fatal("native read ran after its boundary")
				}
				closed(t, input)
				data, err := r.Read(context.Background(), time.Now().Add(time.Second))
				requestFailed(t, requestResult{data, err}, "used")
			})
		}
	}
}

func TestRequestNativeCloseJoinsRetainedCall(t *testing.T) {
	input, _ := socketPair(t, unix.SOCK_STREAM)
	r := takeRequest(t, input)
	copy := *r
	entered, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	r.state.beforeIO = func() { close(entered); <-release }
	results := make(chan requestResult, 1)
	go func() {
		data, err := r.Read(context.Background(), time.Now().Add(time.Second))
		results <- requestResult{data, err}
	}()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("retained call not entered")
	}
	closeResult := make(chan error, 1)
	go func() { closeResult <- copy.Close() }()
	select {
	case <-r.state.stop:
	case <-time.After(time.Second):
		t.Fatal("close did not cancel active read")
	}
	select {
	case err := <-closeResult:
		t.Fatalf("close detached retained call: %v", err)
	default:
	}
	if _, err := input.Stat(); err != nil {
		t.Fatalf("retained descriptor closed while Control active: %v", err)
	}
	unblock()
	requestFailed(t, receiveRequest(t, results), "closed")
	select {
	case err := <-closeResult:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("close did not join retained call")
	}
	closed(t, input)
}

// parentFixture duplicates the borrowed child descriptors while start is active.
// Its independent descriptors model a child process; it never retains parent ends.
type parentFixture struct {
	request, ack, continuation *os.File
}

func parentDup(t *testing.T, f *os.File) *os.File {
	t.Helper()
	fd, err := unix.FcntlInt(f.Fd(), unix.F_DUPFD_CLOEXEC, 3)
	if err != nil {
		t.Fatal(err)
	}
	copy := os.NewFile(uintptr(fd), "fixture")
	t.Cleanup(func() { _ = copy.Close() })
	return copy
}

func (f *parentFixture) start(t *testing.T) func(*os.File, *os.File, *os.File) error {
	t.Helper()
	return func(request, ack, continuation *os.File) error {
		files := []*os.File{request, ack, continuation}
		for i := range files {
			a, err := files[i].Stat()
			if err != nil {
				t.Fatal(err)
			}
			for j := 0; j < i; j++ {
				b, err := files[j].Stat()
				if err != nil {
					t.Fatal(err)
				}
				if os.SameFile(a, b) {
					t.Fatal("child channels share a pipe")
				}
			}
		}
		f.request, f.ack, f.continuation = parentDup(t, request), parentDup(t, ack), parentDup(t, continuation)
		return nil
	}
}

func parentContext(t *testing.T, duration time.Duration) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), duration)
	t.Cleanup(cancel)
	return ctx
}

type parentChildResult struct {
	request []byte
	err     error
}

func parentChild(f *parentFixture, ack []byte, seal bool) <-chan parentChildResult {
	result := make(chan parentChildResult, 1)
	go func() {
		_ = f.request.SetReadDeadline(time.Now().Add(2 * time.Second))
		request, err := io.ReadAll(f.request)
		if err == nil && len(ack) > 0 {
			_, err = f.ack.Write(ack)
		}
		if seal {
			_ = f.ack.Close()
		}
		result <- parentChildResult{request: request, err: err}
	}()
	return result
}

func parentReceive(t *testing.T, result <-chan parentChildResult) parentChildResult {
	t.Helper()
	select {
	case got := <-result:
		return got
	case <-time.After(3 * time.Second):
		t.Fatal("child fixture did not finish")
		return parentChildResult{}
	}
}

func TestParentExchangeBoundariesAndContinue(t *testing.T) {
	for _, size := range []int{1, 8192} {
		t.Run(strconv.Itoa(size), func(t *testing.T) {
			p, err := NewParent()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = p.Close() })
			copy := *p
			f := &parentFixture{}
			request := bytes.Repeat([]byte{'r'}, size)
			ack := bytes.Repeat([]byte{'a'}, 4096)
			var child <-chan parentChildResult
			admitted := false
			got, err := p.Exchange(parentContext(t, time.Second), request, func(r, a, c *os.File) error {
				if err := f.start(t)(r, a, c); err != nil {
					return err
				}
				child = parentChild(f, ack, true)
				return nil
			}, func() error { admitted = true; return nil })
			if err != nil || !admitted || !bytes.Equal(got, ack) {
				t.Fatalf("exchange: ack=%d admitted=%v err=%v", len(got), admitted, err)
			}
			result := parentReceive(t, child)
			if result.err != nil || !bytes.Equal(result.request, request) {
				t.Fatalf("request len=%d err=%v", len(result.request), result.err)
			}
			if _, err := copy.Exchange(parentContext(t, time.Second), request, f.start(t), func() error { return nil }); err == nil {
				t.Fatal("copied owner replayed exchange")
			}
			frame := []byte("continue")
			if err := p.Continue(parentContext(t, time.Second), frame); err != nil {
				t.Fatal(err)
			}
			_ = f.continuation.SetReadDeadline(time.Now().Add(time.Second))
			received, err := io.ReadAll(f.continuation)
			if err != nil || !bytes.Equal(received, frame) {
				t.Fatalf("continuation %q: %v", received, err)
			}
			if err := copy.Continue(parentContext(t, time.Second), frame); err == nil {
				t.Fatal("copied owner replayed continuation")
			}
		})
	}
}

func TestParentRefusalWritesNothing(t *testing.T) {
	p, err := NewParent()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	f := &parentFixture{}
	refused := errors.New("refused")
	var child <-chan parentChildResult
	got, err := p.Exchange(parentContext(t, time.Second), []byte("request"), func(r, a, c *os.File) error {
		if err := f.start(t)(r, a, c); err != nil {
			return err
		}
		child = parentChild(f, nil, false)
		return nil
	}, func() error { return refused })
	if err == nil || len(got) != 0 {
		t.Fatalf("refusal accepted: %q %v", got, err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	result := parentReceive(t, child)
	if result.err != nil || len(result.request) != 0 {
		t.Fatalf("request after refusal: %q %v", result.request, result.err)
	}
	_ = f.continuation.SetReadDeadline(time.Now().Add(time.Second))
	continuation, err := io.ReadAll(f.continuation)
	if err != nil || len(continuation) != 0 {
		t.Fatalf("continuation after refusal: %q %v", continuation, err)
	}
	if err := p.Continue(parentContext(t, time.Second), []byte("continue")); err == nil {
		t.Fatal("continued after refusal")
	}
}

func TestParentRejectsInvalidRequestAndPrematureContinue(t *testing.T) {
	for _, size := range []int{0, 8193} {
		t.Run(strconv.Itoa(size), func(t *testing.T) {
			p, err := NewParent()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = p.Close() })
			started := false
			_, err = p.Exchange(parentContext(t, time.Second), make([]byte, size), func(*os.File, *os.File, *os.File) error { started = true; return nil }, func() error { return nil })
			if err == nil || started {
				t.Fatalf("invalid request accepted, started=%v err=%v", started, err)
			}
		})
	}
	p, err := NewParent()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	if err := p.Continue(parentContext(t, time.Second), []byte("continue")); err == nil {
		t.Fatal("continued before exchange")
	}
}

func TestParentAcknowledgementRequiresBoundedExactEOF(t *testing.T) {
	for _, tc := range []struct {
		name string
		size int
		seal bool
	}{{"empty", 0, true}, {"oversized", 4097, true}, {"withheld EOF", 1, false}} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := NewParent()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = p.Close() })
			f := &parentFixture{}
			var child <-chan parentChildResult
			started := time.Now()
			got, err := p.Exchange(parentContext(t, 100*time.Millisecond), []byte("request"), func(r, a, c *os.File) error {
				if err := f.start(t)(r, a, c); err != nil {
					return err
				}
				child = parentChild(f, bytes.Repeat([]byte{'a'}, tc.size), tc.seal)
				return nil
			}, func() error { return nil })
			if err == nil || len(got) != 0 {
				t.Fatalf("invalid acknowledgement accepted: %d %v", len(got), err)
			}
			if tc.name == "withheld EOF" && time.Since(started) < 70*time.Millisecond {
				t.Fatal("accepted acknowledgement before EOF or deadline")
			}
			if time.Since(started) > 2*time.Second {
				t.Fatal("exchange exceeded bound")
			}
			result := parentReceive(t, child)
			if !bytes.Equal(result.request, []byte("request")) {
				t.Fatalf("request %q: %v", result.request, result.err)
			}
			if err := p.Continue(parentContext(t, time.Second), []byte("continue")); err == nil {
				t.Fatal("continued after failed exchange")
			}
		})
	}
}

func TestParentRequiresDeadlineAndPreservesExchangeDeadline(t *testing.T) {
	t.Run("deadline required", func(t *testing.T) {
		p, err := NewParent()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = p.Close() })
		started := false
		_, err = p.Exchange(context.Background(), []byte("request"), func(*os.File, *os.File, *os.File) error {
			started = true
			return nil
		}, func() error { return nil })
		if err == nil || started {
			t.Fatalf("unbounded exchange: started=%v err=%v", started, err)
		}
	})
	t.Run("original deadline", func(t *testing.T) {
		p, err := NewParent()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = p.Close() })
		f := &parentFixture{}
		var child <-chan parentChildResult
		ctx := parentContext(t, 100*time.Millisecond)
		_, err = p.Exchange(ctx, []byte("request"), func(r, a, c *os.File) error {
			if err := f.start(t)(r, a, c); err != nil {
				return err
			}
			child = parentChild(f, []byte("ack"), true)
			return nil
		}, func() error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		if got := parentReceive(t, child); got.err != nil {
			t.Fatal(got.err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
			t.Fatal("exchange deadline did not expire")
		}
		if err := p.Continue(parentContext(t, time.Second), []byte("continue")); err == nil {
			t.Fatal("continued after exchange deadline")
		}
		_ = p.Close()
		_ = f.continuation.SetReadDeadline(time.Now().Add(time.Second))
		got, err := io.ReadAll(f.continuation)
		if err != nil || len(got) != 0 {
			t.Fatalf("late continuation %q: %v", got, err)
		}
	})
}
