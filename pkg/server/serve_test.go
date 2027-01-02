package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
)

// Real serialized pipe framing; no native child/browser/provider is simulated
// as qualified by these tests. A held reciprocal handler is the protocol peer.
type concurrentFixture struct {
	input    *io.PipeWriter
	output   *io.PipeReader
	terminal chan error
	cancel   context.CancelFunc
	sequence uint64
}

// id names the next ordinary request on this fixture's connection.
func (f *concurrentFixture) id() string { f.sequence++; return seq(f.sequence) }

func concurrentServer(t *testing.T, handler func(context.Context, envelope.Request) (*envelope.Outcome, error)) *concurrentFixture {
	t.Helper()
	server, err := New(Config{
		BuildID:    "build",
		ProfileID:  "test",
		Generation: "generation",
		Methods: map[string]envelope.Method{
			"computer.workspace.read": {Concurrent: true, Handle: handler},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	in, input := io.Pipe()
	output, out := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	f := &concurrentFixture{
		input:    input,
		output:   output,
		terminal: make(chan error, 1),
		cancel:   cancel,
	}
	go func() { f.terminal <- server.Serve(ctx, in, out) }()
	t.Cleanup(func() {
		cancel()
		input.Close()
		output.Close()
		select {
		case <-f.terminal:
		case <-time.After(2 * time.Second):
			t.Error("server retained an owned handler after cancellation")
		}
	})
	f.send(t, request(f.id(), "core.handshake", helloBody, nil))
	if f.read(t).Result == nil {
		t.Fatal("handshake refused")
	}
	return f
}
func (f *concurrentFixture) send(t *testing.T, raw []byte) {
	t.Helper()
	if err := ipc.WriteFrame(f.input, raw); err != nil {
		t.Fatal(err)
	}
}
func (f *concurrentFixture) read(t *testing.T) wire.Response {
	t.Helper()
	var response wire.Response
	if err := json.Unmarshal(f.readFrame(t), &response); err != nil {
		t.Fatal(err)
	}
	return response
}

func (f *concurrentFixture) readFrame(t *testing.T) []byte {
	t.Helper()
	type readResult struct {
		raw []byte
		err error
	}
	result := make(chan readResult, 1)
	go func() {
		raw, err := ipc.ReadFrame(f.output)
		result <- readResult{raw, err}
	}()
	select {
	case got := <-result:
		if got.err != nil {
			t.Fatal(got.err)
		}
		return got.raw
	case <-time.After(2 * time.Second):
		f.cancel()
		t.Fatal("reciprocal transport reader was blocked")
		return nil
	}
}

func TestConcurrentHandlerAllowsReciprocalTrafficAndDeduplicatesBeforeDispatch(t *testing.T) {
	held := make(chan struct{})
	started := make(chan struct{}, 1)
	var calls atomic.Int32
	f := concurrentServer(t, func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		calls.Add(1)
		started <- struct{}{}
		select {
		case <-held:
			return &envelope.Outcome{Status: "ok"}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	ctx := wire.Context{
		ProfileId:         "test",
		BackendGeneration: "generation",
	}
	heldID := f.id()
	raw := request(heldID, "computer.workspace.read", `{}`, &ctx)
	f.send(t, raw)
	<-started
	status := f.id()
	f.send(t, request(status, "core.status", `{}`, &ctx))
	response := f.read(t)
	if response.Result == nil || response.Result.RequestId != status {
		t.Fatalf("status blocked or crossed: %+v", response)
	}
	f.send(t, raw)
	if f.read(t).Error == nil {
		t.Fatal("duplicate admitted while original handler awaits peer")
	}
	if calls.Load() != 1 {
		t.Fatal("owner reentered")
	}
	close(held)
	response = f.read(t)
	if response.Result == nil || response.Result.RequestId != heldID || response.Result.Status != "ok" {
		t.Fatalf("lost original response: %+v", response)
	}
}
func TestConcurrentSaturationRefusesWithoutBlockingCompletionTraffic(t *testing.T) {
	held := make(chan struct{})
	started := make(chan struct{}, 32)
	var calls atomic.Int32
	f := concurrentServer(t, func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		calls.Add(1)
		started <- struct{}{}
		select {
		case <-held:
			return &envelope.Outcome{Status: "ok"}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	ctx := wire.Context{
		ProfileId:         "test",
		BackendGeneration: "generation",
	}
	for i := 0; i < 32; i++ {
		f.send(t, request(f.id(), "computer.workspace.read", `{}`, &ctx))
		<-started
	}
	f.send(t, request(f.id(), "computer.workspace.read", `{}`, &ctx))
	response := f.read(t)
	if response.Result == nil || response.Result.Status != "unavailable" || response.Result.Code == nil || *response.Result.Code != "handler_backpressure" {
		t.Fatalf("missing saturation refusal: %+v", response)
	}
	readable := f.id()
	f.send(t, request(readable, "core.status", `{}`, &ctx))
	if f.read(t).Result.RequestId != readable {
		t.Fatal("completion reader blocked by saturation")
	}
	if calls.Load() != 32 {
		t.Fatal("overflow invoked owner")
	}
	close(held)
	seen := map[string]bool{}
	for i := 0; i < 32; i++ {
		response = f.read(t)
		if response.Result == nil || seen[response.Result.RequestId] {
			t.Fatal("response corruption or duplication")
		}
		seen[response.Result.RequestId] = true
	}
}
func TestConcurrentBoundaryValidationPrecedesOwnerDispatch(t *testing.T) {
	var calls atomic.Int32
	f := concurrentServer(t, func(context.Context, envelope.Request) (*envelope.Outcome, error) {
		calls.Add(1)
		return &envelope.Outcome{Status: "ok"}, nil
	})
	stale := wire.Context{
		ProfileId:         "test",
		BackendGeneration: "other",
	}
	f.send(t, request(f.id(), "computer.workspace.read", `{}`, &stale))
	if f.read(t).Error == nil || calls.Load() != 0 {
		t.Fatal("stale request reached owner")
	}
}
func TestConcurrentCancellationWaitsForExactHandlerTerminal(t *testing.T) {
	started := make(chan struct{})
	stopped := make(chan struct{})
	f := concurrentServer(t, func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		close(started)
		<-ctx.Done()
		close(stopped)
		return nil, ctx.Err()
	})
	ctx := wire.Context{
		ProfileId:         "test",
		BackendGeneration: "generation",
	}
	f.send(t, request(f.id(), "computer.workspace.read", `{}`, &ctx))
	<-started
	f.cancel()
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("handler did not receive cancellation")
	}
	// Fixture cleanup independently requires Serve terminal after worker join.
}

// These tests establish local frame delivery only, using owned memory pipes.
// They do not establish peer acknowledgement or native/provider execution.
type deliveryFixture struct {
	input  *io.PipeWriter
	output *io.PipeReader
	writer *deliveryWriter
	cancel context.CancelFunc
	done   chan struct{}
	err    error // Read only after done, which includes Serve's worker join.
	stop   sync.Once
	io     sync.WaitGroup
	joined chan struct{}
}

var deliveryWriteFailure = errors.New("test response write failed")

// Once armed by the owner, the writer can hold the final payload byte or fail
// a selected write. All successful bytes still pass through a real memory pipe.
type deliveryWriter struct {
	*io.PipeWriter
	armed   atomic.Bool
	mode    string
	phase   int // Serve serializes all writes.
	partial chan struct{}
	release chan struct{}
	closed  chan struct{}
	once    sync.Once
	mu      sync.Mutex
	bytes   bytes.Buffer
}

func (w *deliveryWriter) accepted(p []byte) (int, error) {
	n, err := w.PipeWriter.Write(p)
	w.mu.Lock()
	w.bytes.Write(p[:n])
	w.mu.Unlock()
	return n, err
}

func (w *deliveryWriter) Write(p []byte) (int, error) {
	if !w.armed.Load() {
		return w.accepted(p)
	}
	w.phase++
	switch w.mode {
	case "hold_tail":
		if w.phase == 2 {
			n, err := w.accepted(p[:len(p)-1])
			close(w.partial)
			return n, err
		}
		if w.phase == 3 {
			select {
			case <-w.release:
			case <-w.closed:
				return 0, io.ErrClosedPipe
			}
		}
	case "header_error":
		return 0, deliveryWriteFailure
	case "partial_body_error":
		if w.phase == 2 {
			n, _ := w.accepted(p[:len(p)/2])
			return n, deliveryWriteFailure
		}
	case "complete_body_error":
		if w.phase == 2 {
			n, _ := w.accepted(p)
			return n, deliveryWriteFailure
		}
	case "zero_body_write":
		if w.phase == 2 {
			return 0, nil
		}
	}
	return w.accepted(p)
}

func (w *deliveryWriter) Close() error {
	w.once.Do(func() { close(w.closed) })
	return w.PipeWriter.Close()
}

func (w *deliveryWriter) snapshot() []byte {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]byte(nil), w.bytes.Bytes()...)
}

type deliveryEvent struct {
	request   envelope.Request
	delivered bool
	written   []byte
}

type deliveryRecorder struct {
	mu     sync.Mutex
	events []deliveryEvent
	notify chan deliveryEvent
}

func newDeliveryRecorder() *deliveryRecorder {
	return &deliveryRecorder{notify: make(chan deliveryEvent, 64)}
}

func (r *deliveryRecorder) callback(w *deliveryWriter) func(envelope.Request, bool) {
	return func(request envelope.Request, delivered bool) {
		event := deliveryEvent{
			request:   request,
			delivered: delivered,
			written:   w.snapshot(),
		}
		r.mu.Lock()
		r.events = append(r.events, event)
		r.mu.Unlock()
		select {
		case r.notify <- event:
		default:
		}
	}
}

func (r *deliveryRecorder) snapshot() []deliveryEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]deliveryEvent(nil), r.events...)
}

func newDeliveryFixture(t *testing.T, concurrent bool, mode string, recorder *deliveryRecorder, handle func(context.Context, envelope.Request) (*envelope.Outcome, error)) *deliveryFixture {
	t.Helper()
	in, input := io.Pipe()
	output, out := io.Pipe()
	w := &deliveryWriter{
		PipeWriter: out,
		mode:       mode,
		partial:    make(chan struct{}),
		release:    make(chan struct{}),
		closed:     make(chan struct{}),
	}
	s, err := New(Config{
		BuildID:    "build",
		ProfileID:  "test",
		Generation: "generation",
		Methods: map[string]envelope.Method{
			"task.handoff.create": {
				Concurrent: concurrent,
				Handle: func(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
					if mode != "" {
						w.armed.Store(true)
					}
					return handle(ctx, request)
				},
				AfterReply: recorder.callback(w),
			},
		},
	})
	if err != nil {
		input.Close()
		in.Close()
		output.Close()
		out.Close()
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	f := &deliveryFixture{
		input:  input,
		output: output,
		writer: w,
		cancel: cancel,
		done:   make(chan struct{}),
		joined: make(chan struct{}),
	}
	go func() {
		f.err = s.Serve(ctx, in, w)
		close(f.done)
	}()
	t.Cleanup(func() { f.shutdown(t) })
	f.send(t, request(seq(1), "core.handshake", helloBody, nil))
	if response := f.read(t); response.Result == nil || response.Result.Status != "ok" {
		t.Fatalf("handshake: %+v", response)
	}
	return f
}

func (f *deliveryFixture) shutdown(t *testing.T) {
	t.Helper()
	f.stop.Do(func() {
		f.cancel()
		f.input.Close()
		f.output.Close()
		f.writer.Close()
		go func() {
			f.io.Wait()
			close(f.joined)
		}()
	})
	select {
	case <-f.done:
	case <-time.After(2 * time.Second):
		t.Error("Serve did not join the owned handlers after cancellation")
	}
	select {
	case <-f.joined:
	case <-time.After(2 * time.Second):
		t.Error("test I/O did not join after closing the owned pipes")
	}
}

func deliveryWait[T any](t *testing.T, f *deliveryFixture, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(2 * time.Second):
		f.shutdown(t)
		// Closing the owned endpoints also joins a blocked test reader/writer.
		select {
		case <-ch:
		case <-time.After(2 * time.Second):
			t.Error("test operation did not terminate after pipe closure")
		}
		t.Fatal("timed out waiting for local delivery")
		var zero T
		return zero
	}
}

func (f *deliveryFixture) send(t *testing.T, raw []byte) {
	t.Helper()
	done := make(chan error, 1)
	f.io.Add(1)
	go func() {
		defer f.io.Done()
		done <- ipc.WriteFrame(f.input, raw)
	}()
	if err := deliveryWait(t, f, done); err != nil {
		t.Fatal(err)
	}
}

func (f *deliveryFixture) read(t *testing.T) wire.Response {
	t.Helper()
	type result struct {
		response wire.Response
		err      error
	}
	done := make(chan result, 1)
	f.io.Add(1)
	go func() {
		defer f.io.Done()
		raw, err := ipc.ReadFrame(f.output)
		var response wire.Response
		if err == nil {
			err = json.Unmarshal(raw, &response)
		}
		done <- result{response, err}
	}()
	got := deliveryWait(t, f, done)
	if got.err != nil {
		t.Fatal(got.err)
	}
	return got.response
}

func deliveryRequest(t *testing.T, id string, operation *string, bound wire.Context) []byte {
	t.Helper()
	raw, err := json.Marshal(wire.Request{
		Jsonrpc: "2.0",
		Id:      id,
		Method:  "task.handoff.create",
		Params: wire.Call{
			Context:     &bound,
			OperationId: operation,
			Body:        json.RawMessage(`{"probe":"delivery"}`),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func deliveryContext() wire.Context {
	return wire.Context{
		ProfileId:         "test",
		BackendGeneration: "generation",
	}
}

func assertDeliveryRequest(t *testing.T, event deliveryEvent, id string, delivered bool) {
	t.Helper()
	if event.request.RequestID != id || event.request.OperationID != "exact-op" || string(event.request.Body) != `{"probe":"delivery"}` || event.delivered != delivered {
		t.Fatalf("callback identity/delivery: %+v", event)
	}
}

func TestResponseDeliveryAfterCompleteOKFrame(t *testing.T) {
	for _, concurrent := range []bool{false, true} {
		t.Run(fmt.Sprintf("concurrent=%t", concurrent), func(t *testing.T) {
			recorder := newDeliveryRecorder()
			var calls atomic.Int32
			f := newDeliveryFixture(t, concurrent, "hold_tail", recorder, func(context.Context, envelope.Request) (*envelope.Outcome, error) {
				calls.Add(1)
				return &envelope.Outcome{
					Status: "ok",
					Data:   json.RawMessage(`{"accepted":true}`),
				}, nil
			})
			f.send(t, deliveryRequest(t, seq(2), optional("exact-op"), deliveryContext()))
			type frameResult struct {
				raw []byte
				err error
			}
			readDone := make(chan frameResult, 1)
			f.io.Add(1)
			go func() {
				defer f.io.Done()
				raw, err := ipc.ReadFrame(f.output)
				readDone <- frameResult{raw, err}
			}()
			deliveryWait(t, f, f.writer.partial)
			if len(recorder.snapshot()) != 0 {
				t.Fatal("callback ran before the complete frame was written")
			}
			close(f.writer.release)
			if got := deliveryWait(t, f, readDone); got.err != nil {
				t.Fatal(got.err)
			}
			event := deliveryWait(t, f, recorder.notify)
			assertDeliveryRequest(t, event, seq(2), true)
			frames := bytes.NewReader(event.written)
			for _, id := range []string{seq(1), seq(2)} {
				raw, err := ipc.ReadFrame(frames)
				if err != nil {
					t.Fatalf("callback preceded complete %s frame: %v", id, err)
				}
				var response wire.Response
				if err := json.Unmarshal(raw, &response); err != nil || response.Result == nil || response.Result.RequestId != id || response.Result.Status != "ok" {
					t.Fatalf("written %s response: %+v, %v", id, response, err)
				}
			}
			if frames.Len() != 0 {
				t.Fatal("unexpected bytes after the complete OK frame")
			}
			f.shutdown(t)
			if calls.Load() != 1 || len(recorder.snapshot()) != 1 {
				t.Fatal("owner or callback was invoked more than once")
			}
		})
	}
}

func TestResponseDeliveryWriteFailure(t *testing.T) {
	for _, concurrent := range []bool{false, true} {
		for _, mode := range []string{"header_error", "partial_body_error", "complete_body_error", "zero_body_write"} {
			t.Run(fmt.Sprintf("concurrent=%t/%s", concurrent, mode), func(t *testing.T) {
				recorder := newDeliveryRecorder()
				var calls atomic.Int32
				f := newDeliveryFixture(t, concurrent, mode, recorder, func(context.Context, envelope.Request) (*envelope.Outcome, error) {
					calls.Add(1)
					return &envelope.Outcome{Status: "ok"}, nil
				})
				drained := make(chan error, 1)
				f.io.Add(1)
				go func() {
					defer f.io.Done()
					_, err := io.Copy(io.Discard, f.output)
					drained <- err
				}()
				f.send(t, deliveryRequest(t, seq(2), optional("exact-op"), deliveryContext()))
				assertDeliveryRequest(t, deliveryWait(t, f, recorder.notify), seq(2), false)
				deliveryWait(t, f, f.done)
				deliveryWait(t, f, drained)
				want := deliveryWriteFailure
				if mode == "zero_body_write" {
					want = io.ErrShortWrite
				}
				if !errors.Is(f.err, want) || !strings.Contains(f.err.Error(), "response delivery unknown") {
					t.Fatalf("missing delivery failure: %v", f.err)
				}
				if calls.Load() != 1 || len(recorder.snapshot()) != 1 {
					t.Fatal("write failure replayed owner or callback")
				}
			})
		}
	}
}

func TestResponseDeliveryOwnerOutcome(t *testing.T) {
	for _, concurrent := range []bool{false, true} {
		for _, test := range []struct {
			name    string
			outcome *envelope.Outcome
			err     error
			status  string
			code    string
		}{
			{"owner_error", &envelope.Outcome{Status: "ok"}, errors.New("owner failed"), "unknown", "owner_outcome_unknown"},
			{"nil_outcome", nil, nil, "unknown", "owner_outcome_unknown"},
			{"refused", &envelope.Outcome{
				Status: "refused",
				Code:   "owner_refused",
			}, nil, "refused", "owner_refused"},
			{"invalid_status", &envelope.Outcome{Status: "invalid"}, nil, "unknown", "owner_output_invalid"},
			{"invalid_json", &envelope.Outcome{
				Status: "ok",
				Data:   json.RawMessage(`{`),
			}, nil, "unknown", "owner_output_invalid"},
			{"duplicate_json_key", &envelope.Outcome{
				Status: "ok",
				Data:   json.RawMessage(`{"x":1,"x":2}`),
			}, nil, "unknown", "owner_output_invalid"},
			{"invalid_code", &envelope.Outcome{
				Status: "ok",
				Code:   "bad\ncode",
			}, nil, "unknown", "owner_output_invalid"},
			{"oversized_data", &envelope.Outcome{
				Status: "ok",
				Data:   json.RawMessage(`"` + strings.Repeat("a", ipc.MaxFrameBytes) + `"`),
			}, nil, "unknown", "owner_output_bound"},
			{"escaped_data_expansion", &envelope.Outcome{
				Status: "ok",
				Data:   json.RawMessage(`"` + strings.Repeat("<", ipc.MaxFrameBytes/4) + `"`),
			}, nil, "unknown", "owner_output_bound"},
			{"oversized_code", &envelope.Outcome{
				Status: "ok",
				Code:   strings.Repeat("a", 257),
			}, nil, "unknown", "owner_output_bound"},
		} {
			t.Run(fmt.Sprintf("concurrent=%t/%s", concurrent, test.name), func(t *testing.T) {
				recorder := newDeliveryRecorder()
				var calls atomic.Int32
				f := newDeliveryFixture(t, concurrent, "", recorder, func(context.Context, envelope.Request) (*envelope.Outcome, error) {
					calls.Add(1)
					return test.outcome, test.err
				})
				f.send(t, deliveryRequest(t, seq(2), optional("exact-op"), deliveryContext()))
				response := f.read(t)
				if response.Id == nil || *response.Id != seq(2) || response.Result == nil || response.Result.Status != test.status || response.Result.Code == nil || *response.Result.Code != test.code || response.Result.RequestId != seq(2) || response.Result.OperationId == nil || *response.Result.OperationId != "exact-op" || response.Result.Context != deliveryContext() || len(response.Result.Data) != 0 {
					t.Fatalf("normalized owner output: %+v", response)
				}
				assertDeliveryRequest(t, deliveryWait(t, f, recorder.notify), seq(2), false)
				f.send(t, request(seq(3), "core.status", `{}`, &wire.Context{
					ProfileId:         "test",
					BackendGeneration: "generation",
				}))
				if after := f.read(t); after.Result == nil || after.Result.Status != "ok" || after.Result.RequestId != seq(3) {
					t.Fatalf("owner output closed unrelated traffic: %+v", after)
				}
				f.shutdown(t)
				if calls.Load() != 1 || len(recorder.snapshot()) != 1 {
					t.Fatal("owner or callback was replayed")
				}
			})
		}
	}
}

func TestAMethodAnsweredInOrderCannotRunBesideOthers(t *testing.T) {
	for how, method := range map[string]envelope.Method{
		"concurrent": {Concurrent: true},
		"shared":     {Shared: true},
		"ahead":      {Ahead: true},
	} {
		t.Run(how, func(t *testing.T) { refusesInOrder(t, method) })
	}
}

func refusesInOrder(t *testing.T, method envelope.Method) {
	t.Helper()
	method.Handle = func(context.Context, envelope.Request) (*envelope.Outcome, error) {
		return &envelope.Outcome{Status: "ok"}, nil
	}
	ordered := 0
	for _, name := range wire.MethodNames() {
		if name == "core.handshake" || name == "core.status" {
			continue
		}
		_, err := New(Config{
			BuildID:    "build",
			ProfileID:  "test",
			Generation: "generation",
			Methods:    map[string]envelope.Method{name: method},
		})
		if (err != nil) != wire.AnsweredInOrder(name) {
			t.Fatal(name, err)
		}
		if err != nil {
			ordered++
		}
	}
	if ordered == 0 {
		t.Fatal("no method is answered in order")
	}
}

// The desktop takes the answer to a status request for the proof that every
// earlier request that is not Concurrent was answered before it.
func TestStatusIsAnsweredAfterTheEarlierSerialRequest(t *testing.T) {
	held := make(chan struct{})
	started := make(chan struct{})
	f := newDeliveryFixture(t, false, "", newDeliveryRecorder(), func(context.Context, envelope.Request) (*envelope.Outcome, error) {
		close(started)
		<-held
		return &envelope.Outcome{Status: "ok"}, nil
	})
	f.send(t, deliveryRequest(t, seq(2), optional("exact-op"), deliveryContext()))
	deliveryWait(t, f, started)
	sent := make(chan error, 1)
	go func() {
		sent <- ipc.WriteFrame(f.input, request(seq(3), "core.status", `{}`, &wire.Context{
			ProfileId:         "test",
			BackendGeneration: "generation",
		}))
	}()
	// Long enough for a status that does not wait to be answered first.
	time.AfterFunc(100*time.Millisecond, func() { close(held) })
	for _, id := range []string{seq(2), seq(3)} {
		if response := f.read(t); response.Result == nil || response.Result.RequestId != id {
			t.Fatalf("want the answer of %s, got %+v", id, response)
		}
	}
	if err := deliveryWait(t, f, sent); err != nil {
		t.Fatal(err)
	}
}

func TestResponseDeliveryUninvokedHandler(t *testing.T) {
	for _, concurrent := range []bool{false, true} {
		t.Run(fmt.Sprintf("concurrent=%t", concurrent), func(t *testing.T) {
			recorder := newDeliveryRecorder()
			var calls atomic.Int32
			f := newDeliveryFixture(t, concurrent, "", recorder, func(context.Context, envelope.Request) (*envelope.Outcome, error) {
				calls.Add(1)
				return &envelope.Outcome{Status: "ok"}, nil
			})
			stale := deliveryContext()
			stale.BackendGeneration = "old"
			for _, test := range []struct {
				raw  []byte
				code int32
			}{
				{deliveryRequest(t, seq(2), nil, deliveryContext()), -32602},
				{deliveryRequest(t, seq(3), optional("exact-op"), stale), -32002},
				{deliveryRequest(t, "bad identity", optional("exact-op"), deliveryContext()), -32600},
			} {
				f.send(t, test.raw)
				if response := f.read(t); response.Error == nil || response.Error.Code != test.code {
					t.Fatalf("invalid identity admitted: %+v", response)
				}
			}
			if calls.Load() != 0 || len(recorder.snapshot()) != 0 {
				t.Fatal("rejected identity invoked owner or callback")
			}
			// The two refused identities consumed sequences 2 and 3.
			raw := deliveryRequest(t, seq(4), optional("exact-op"), deliveryContext())
			f.send(t, raw)
			if response := f.read(t); response.Result == nil || response.Result.Status != "ok" {
				t.Fatalf("valid request refused: %+v", response)
			}
			assertDeliveryRequest(t, deliveryWait(t, f, recorder.notify), seq(4), true)
			f.send(t, raw)
			if response := f.read(t); response.Error == nil || response.Error.Code != -32600 {
				t.Fatalf("duplicate admitted: %+v", response)
			}
			f.shutdown(t)
			if calls.Load() != 1 || len(recorder.snapshot()) != 1 {
				t.Fatal("uninvoked duplicate received a callback")
			}
		})
	}
}

func TestResponseDeliveryConcurrentBackpressureAndCancellation(t *testing.T) {
	recorder := newDeliveryRecorder()
	started := make(chan struct{}, 32)
	var calls atomic.Int32
	var stopped atomic.Int32
	f := newDeliveryFixture(t, true, "", recorder, func(ctx context.Context, _ envelope.Request) (*envelope.Outcome, error) {
		calls.Add(1)
		started <- struct{}{}
		<-ctx.Done()
		stopped.Add(1)
		return nil, ctx.Err()
	})
	for i := 0; i < 32; i++ {
		f.send(t, deliveryRequest(t, seq(uint64(i)+2), optional("exact-op"), deliveryContext()))
		deliveryWait(t, f, started)
	}
	f.send(t, deliveryRequest(t, seq(34), optional("exact-op"), deliveryContext()))
	response := f.read(t)
	if response.Result == nil || response.Result.RequestId != seq(34) || response.Result.Status != "unavailable" || response.Result.Code == nil || *response.Result.Code != "handler_backpressure" {
		t.Fatalf("backpressure: %+v", response)
	}
	f.send(t, deliveryRequest(t, seq(2), optional("exact-op"), deliveryContext()))
	if response := f.read(t); response.Error == nil || response.Error.Code != -32600 {
		t.Fatalf("pending duplicate admitted: %+v", response)
	}
	if calls.Load() != 32 || len(recorder.snapshot()) != 0 {
		t.Fatal("backpressure/duplicate invoked owner or callback")
	}
	f.shutdown(t)
	if calls.Load() != 32 || stopped.Load() != 32 {
		t.Fatal("cancellation did not join exactly the admitted handlers")
	}
	events := recorder.snapshot()
	if len(events) != 32 {
		t.Fatalf("cancellation callbacks: %d, want 32", len(events))
	}
	seen := make(map[string]bool)
	for _, event := range events {
		assertDeliveryRequest(t, event, event.request.RequestID, false)
		if !strings.HasPrefix(event.request.RequestID, "desktop-call:"+testNonce+":") || event.request.RequestID == seq(34) || seen[event.request.RequestID] {
			t.Fatalf("uninvoked or duplicate callback: %+v", event)
		}
		seen[event.request.RequestID] = true
	}
}

// heldCalls is an owner whose every call says that it entered and then waits to
// be released by its request ID.
type heldCalls struct {
	mu      sync.Mutex
	gates   map[string]chan struct{}
	entered chan string
}

func (h *heldCalls) gate(id string) chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.gates[id] == nil {
		h.gates[id] = make(chan struct{})
	}
	return h.gates[id]
}

func (h *heldCalls) release(id string) { close(h.gate(id)) }

// sharedConnection is one connection with a shared read, a call that runs alone,
// an effect and a concurrent call that is none of those.
type sharedConnection struct {
	*concurrentFixture
	held  *heldCalls
	bound wire.Context
	// frames go to the server from one writer, which blocks while the server
	// reads nothing more.
	frames chan []byte
}

// everyReader runs a test over a connection that is read between its calls, and
// over one that is read beside them for an Ahead method: the order is the same.
func everyReader(t *testing.T, test func(*testing.T, ...string)) {
	t.Run("between its calls", func(t *testing.T) { test(t) })
	t.Run("beside its calls", func(t *testing.T) { test(t, memberWatch) })
}

const memberWatch = "computer.member.observe"

func sharedServer(t *testing.T, handle func(*heldCalls) func(context.Context, envelope.Request) (*envelope.Outcome, error), ahead ...string) *sharedConnection {
	t.Helper()
	held := &heldCalls{
		gates:   map[string]chan struct{}{},
		entered: make(chan string, 64),
	}
	owner := handle(held)
	methods := map[string]envelope.Method{
		"computer.workspace.read":   {Shared: true, Handle: owner},
		"computer.workspace.search": {Handle: owner},
		"computer.workspace.write":  {Concurrent: true, Handle: owner},
		"computer.workspace.list":   {Concurrent: true, Handle: owner},
	}
	for _, name := range ahead {
		methods[name] = envelope.Method{
			Ahead:  true,
			Handle: owner,
		}
	}
	return heldServer(t, held, methods)
}

func heldServer(t *testing.T, held *heldCalls, methods map[string]envelope.Method) *sharedConnection {
	t.Helper()
	server, err := New(Config{
		BuildID:    "build",
		ProfileID:  "test",
		Generation: "generation",
		Methods:    methods,
	})
	if err != nil {
		t.Fatal(err)
	}
	in, input := io.Pipe()
	output, out := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	c := &sharedConnection{
		concurrentFixture: &concurrentFixture{
			input:    input,
			output:   output,
			terminal: make(chan error, 1),
			cancel:   cancel,
		},
		held: held,
		bound: wire.Context{
			ProfileId:         "test",
			BackendGeneration: "generation",
		},
		frames: make(chan []byte, 64),
	}
	go func() { c.terminal <- server.Serve(ctx, in, out) }()
	wrote := make(chan struct{})
	go func() {
		defer close(wrote)
		for frame := range c.frames {
			if ipc.WriteFrame(input, frame) != nil {
				return
			}
		}
	}()
	t.Cleanup(func() {
		cancel()
		input.Close()
		output.Close()
		close(c.frames)
		<-wrote
		select {
		case <-c.terminal:
		case <-time.After(2 * time.Second):
			t.Error("server retained an owned handler after cancellation")
		}
	})
	c.frames <- request(c.id(), "core.handshake", helloBody, nil)
	if c.read(t).Result == nil {
		t.Fatal("handshake refused")
	}
	return c
}

func untilReleased(h *heldCalls) func(context.Context, envelope.Request) (*envelope.Outcome, error) {
	return func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		gate := h.gate(r.RequestID)
		h.entered <- r.RequestID
		select {
		case <-gate:
			return &envelope.Outcome{Status: "ok"}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (c *sharedConnection) ask(method string) string {
	id := c.id()
	c.frames <- request(id, method, `{}`, &c.bound)
	return id
}

func (c *sharedConnection) effect(t *testing.T) string {
	t.Helper()
	id, operation := c.id(), "effect-1"
	raw, err := json.Marshal(wire.Request{
		Jsonrpc: "2.0",
		Id:      id,
		Method:  "computer.workspace.write",
		Params: wire.Call{
			Context:     &c.bound,
			OperationId: &operation,
			Body:        json.RawMessage(`{}`),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	c.frames <- raw
	return id
}

// enters requires that exactly these calls reach the owner next, in any order.
func (c *sharedConnection) enters(t *testing.T, ids ...string) {
	t.Helper()
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	for range ids {
		select {
		case id := <-c.held.entered:
			if !want[id] {
				t.Fatalf("%s reached its owner early", id)
			}
			delete(want, id)
		case <-time.After(2 * time.Second):
			t.Fatalf("not reached: %v", want)
		}
	}
}

func (c *sharedConnection) waits(t *testing.T) {
	t.Helper()
	select {
	case id := <-c.held.entered:
		t.Fatalf("%s reached its owner early", id)
	case <-time.After(100 * time.Millisecond):
	}
}

func (c *sharedConnection) answers(t *testing.T, id string) {
	t.Helper()
	got := c.read(t)
	if got.Result == nil || got.Result.Status != "ok" || got.Result.RequestId != id {
		t.Fatalf("answer of %s: %+v", id, got)
	}
}

const browserQuitPollID = "desktop-poll-browser:" + testNonce + ":1"

func heldBrowserPoll(held *heldCalls) envelope.Method {
	wait := untilReleased(held)
	return envelope.Method{
		Concurrent: true,
		Lane: envelope.Lane{
			Name: "browser",
			Body: "BrowserNext",
		},
		Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
			if _, err := wait(ctx, r); err != nil {
				return nil, err
			}
			return &envelope.Outcome{
				Status: "ok",
				Data:   json.RawMessage(`{}`),
			}, nil
		},
	}
}

func (c *sharedConnection) startPollAndQuit(t *testing.T, method, operation, body string) string {
	t.Helper()
	c.frames <- request(browserQuitPollID, "chat.browser.next", `{"deadlineMillis":"1"}`, &c.bound)
	c.enters(t, browserQuitPollID)
	id := c.id()
	frame, err := json.Marshal(wire.Request{
		Jsonrpc: "2.0",
		Id:      id,
		Method:  method,
		Params: wire.Call{
			Context:     &c.bound,
			OperationId: optional(operation),
			Body:        json.RawMessage(body),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	c.frames <- frame
	c.enters(t, id)
	return id
}

func (c *sharedConnection) quitReply(t *testing.T, effectID, operation, status string) string {
	t.Helper()
	raw := c.readFrame(t)
	var reply struct {
		ID     string `json:"id"`
		Result struct {
			RequestID   string          `json:"requestId"`
			OperationID json.RawMessage `json:"operationId"`
			Status      string          `json:"status"`
		} `json:"result"`
	}
	if err := wire.Validate("Response", raw); err != nil {
		t.Fatalf("invalid response: %s: %v", raw, err)
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		t.Fatal(err)
	}
	if reply.ID != reply.Result.RequestID {
		t.Fatalf("crossed response: %s", raw)
	}
	switch reply.ID {
	case browserQuitPollID:
		// A JSON null would also decode to a nil *string in wire.Outcome.
		if reply.Result.OperationID != nil || reply.Result.Status != "ok" {
			t.Fatalf("poll acquired an operation or failed: %s", raw)
		}
	case effectID:
		if string(reply.Result.OperationID) != `"`+operation+`"` || reply.Result.Status != status {
			t.Fatalf("Quit effect lost its operation or outcome: %s", raw)
		}
	default:
		t.Fatalf("unexpected response: %s", raw)
	}
	return reply.ID
}

// A browser poll may answer on either side of the ordered Quit drain. Hold
// both calls until the test chooses which complete frame leaves first.
func TestBrowserPollAndQuitDrainKeepOperationIdentity(t *testing.T) {
	const operation = "quit-drain-op"
	for _, pollFirst := range []bool{true, false} {
		for _, status := range []string{"ok", "refused", "unknown"} {
			t.Run(fmt.Sprintf("pollFirst=%t/%s", pollFirst, status), func(t *testing.T) {
				held := &heldCalls{
					gates:   map[string]chan struct{}{},
					entered: make(chan string, 2),
				}
				wait := untilReleased(held)
				drain := func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
					if _, err := wait(ctx, r); err != nil {
						return nil, err
					}
					switch status {
					case "refused":
						return &envelope.Outcome{
							Status: "refused",
							Code:   "TASK_OPERATION_IN_PROGRESS",
						}, nil
					case "unknown":
						return nil, errors.New("owner failed")
					default:
						return &envelope.Outcome{
							Status: "ok",
							Data:   json.RawMessage(`{"revision":"1"}`),
						}, nil
					}
				}
				c := heldServer(t, held, map[string]envelope.Method{
					"chat.browser.next":   heldBrowserPoll(held),
					"task.registry.drain": {Handle: drain},
				})
				drainID := c.startPollAndQuit(t, "task.registry.drain", operation, `{}`)
				order := []string{browserQuitPollID, drainID}
				if !pollFirst {
					order[0], order[1] = order[1], order[0]
				}
				for _, id := range order {
					held.release(id)
					if got := c.quitReply(t, drainID, operation, status); got != id {
						t.Fatalf("expected %s, received %s", id, got)
					}
				}
			})
		}
	}
}

// The desktop also has an Ahead reader. Both concurrent replies can contend
// for the writer when Quit releases them together.
func TestBrowserPollAndConnectorStopKeepOperationIdentity(t *testing.T) {
	const operation = "quit-stop-op"
	const body = `{"kind":"quit","deadlineMillis":"1800000000000"}`
	if err := wire.Validate("ComputerConnectorStop", []byte(body)); err != nil {
		t.Fatal(err)
	}
	held := &heldCalls{
		gates:   map[string]chan struct{}{},
		entered: make(chan string, 2),
	}
	release := held.gate(browserQuitPollID)
	stop := func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		held.entered <- r.RequestID
		select {
		case <-release:
			return nil, errors.New("stop outcome unknown")
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	c := heldServer(t, held, map[string]envelope.Method{
		memberWatch:               {Ahead: true, Handle: untilReleased(held)},
		"chat.browser.next":       heldBrowserPoll(held),
		"computer.connector.stop": {Concurrent: true, Handle: stop},
	})
	stopID := c.startPollAndQuit(t, "computer.connector.stop", operation, body)
	close(release)
	first := c.quitReply(t, stopID, operation, "unknown")
	second := c.quitReply(t, stopID, operation, "unknown")
	if first == second {
		t.Fatalf("duplicate reply for %s", first)
	}
}

func TestSharedCallsRunBesideEachOtherUpToTheirBoundAndThenWaitInOrder(t *testing.T) {
	everyReader(t, sharedCallsRunBesideEachOtherUpToTheirBoundAndThenWaitInOrder)
}

func sharedCallsRunBesideEachOtherUpToTheirBoundAndThenWaitInOrder(t *testing.T, ahead ...string) {
	t.Helper()
	c := sharedServer(t, untilReleased, ahead...)
	var reads []string
	for range sharedCalls {
		reads = append(reads, c.ask("computer.workspace.read"))
	}
	c.enters(t, reads...)
	past := c.ask("computer.workspace.read")
	status := c.ask("core.status")
	c.waits(t)
	// The answers come in the order the calls ended.
	c.held.release(reads[2])
	c.answers(t, reads[2])
	c.enters(t, past)
	c.answers(t, status)
	c.held.release(past)
	c.answers(t, past)
	for _, id := range append(reads[:2:2], reads[3:]...) {
		c.held.release(id)
		c.answers(t, id)
	}
}

func TestAnEffectAndACallThatRunsAloneStartAfterTheSharedCallsBeforeThem(t *testing.T) {
	everyReader(t, anEffectAndACallThatRunsAloneStartAfterTheSharedCallsBeforeThem)
}

func anEffectAndACallThatRunsAloneStartAfterTheSharedCallsBeforeThem(t *testing.T, ahead ...string) {
	t.Helper()
	c := sharedServer(t, untilReleased, ahead...)
	before := c.ask("computer.workspace.read")
	c.enters(t, before)
	// A concurrent call without an operation ID is not held back.
	beside := c.ask("computer.workspace.list")
	c.enters(t, beside)
	effect := c.effect(t)
	c.waits(t)
	c.held.release(before)
	c.answers(t, before)
	c.enters(t, effect)
	// A read behind a running effect runs beside it, as it did.
	after := c.ask("computer.workspace.read")
	c.enters(t, after)
	alone := c.ask("computer.workspace.search")
	c.waits(t)
	c.held.release(after)
	c.answers(t, after)
	c.enters(t, alone)
	for _, id := range []string{alone, effect, beside} {
		c.held.release(id)
		c.answers(t, id)
	}
}

func TestCloseJoinsEverySharedCallAndReachesNoneThatWaited(t *testing.T) {
	everyReader(t, closeJoinsEverySharedCallAndReachesNoneThatWaited)
}

func closeJoinsEverySharedCallAndReachesNoneThatWaited(t *testing.T, ahead ...string) {
	t.Helper()
	cancelled := make(chan struct{}, sharedCalls+1)
	finish := make(chan struct{})
	c := sharedServer(t, func(h *heldCalls) func(context.Context, envelope.Request) (*envelope.Outcome, error) {
		return func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
			h.entered <- r.RequestID
			<-ctx.Done()
			cancelled <- struct{}{}
			<-finish
			return nil, ctx.Err()
		}
	}, ahead...)
	var reads []string
	for range sharedCalls {
		reads = append(reads, c.ask("computer.workspace.read"))
	}
	c.enters(t, reads...)
	c.ask("computer.workspace.read")
	c.waits(t)
	c.cancel()
	for range sharedCalls {
		select {
		case <-cancelled:
		case <-time.After(2 * time.Second):
			t.Fatal("a shared call did not receive cancellation")
		}
	}
	select {
	case err := <-c.terminal:
		t.Fatalf("Serve left its calls behind: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(finish)
	select {
	case err := <-c.terminal:
		c.terminal <- err
	case <-time.After(2 * time.Second):
		t.Fatal("Serve did not end after its calls")
	}
	c.waits(t)
}

// A waiting read of an Ahead method is served at once, whatever its connection
// has under way or waiting: a call that runs alone, the calls behind it, shared
// calls without a place and an effect that waits for them. What waits keeps its
// order.
func TestAnAheadReadWaitsForNothingSentBeforeIt(t *testing.T) {
	c := sharedServer(t, untilReleased, memberWatch)
	hears := func(when string) {
		t.Helper()
		watch := c.ask(memberWatch)
		select {
		case id := <-c.held.entered:
			if id != watch {
				t.Fatalf("%s: %s reached its owner instead of the watch", when, id)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("%s: the watch waits", when)
		}
		c.held.release(watch)
		c.answers(t, watch)
	}
	alone := c.ask("computer.workspace.search")
	c.enters(t, alone)
	hears("under a call that runs alone")
	second, status := c.ask("computer.workspace.search"), c.ask("core.status")
	hears("behind a second one")
	c.held.release(alone)
	c.answers(t, alone)
	c.enters(t, second)
	c.held.release(second)
	c.answers(t, second)
	c.answers(t, status)

	var reads []string
	for range sharedCalls {
		reads = append(reads, c.ask("computer.workspace.read"))
	}
	c.enters(t, reads...)
	past, effect := c.ask("computer.workspace.read"), c.effect(t)
	hears("behind a full set of shared calls and an effect")
	c.held.release(reads[0])
	c.answers(t, reads[0])
	c.enters(t, past)
	hears("behind an effect that waits for the shared calls")
	for _, id := range append(reads[1:], past) {
		c.held.release(id)
		c.answers(t, id)
	}
	c.enters(t, effect)
	c.held.release(effect)
	c.answers(t, effect)
}

// An Ahead call takes a place of the Concurrent ones, so a peer that sends them
// without end is refused and not queued.
func TestAnAheadReadIsRefusedBeyondThePlacesOfConcurrentCalls(t *testing.T) {
	c := sharedServer(t, untilReleased, memberWatch)
	var under []string
	for range 32 {
		id := c.ask(memberWatch)
		c.enters(t, id)
		under = append(under, id)
	}
	past := c.ask(memberWatch)
	if got := c.read(t); got.Result == nil || got.Result.RequestId != past || got.Result.Status != "unavailable" || got.Result.Code == nil || *got.Result.Code != "handler_backpressure" {
		t.Fatalf("a watch beyond the places: %+v", got)
	}
	for _, id := range under {
		c.held.release(id)
		c.answers(t, id)
	}
}

// The peer closes its end after the calls that wait: each of them still runs,
// in the order sent, before Serve ends.
func TestCallsThatWaitRunAfterThePeerClosedItsEnd(t *testing.T) {
	c := sharedServer(t, untilReleased, memberWatch)
	first := c.ask("computer.workspace.search")
	c.enters(t, first)
	second := c.ask("computer.workspace.search")
	// Answered ahead of it, so the second one was read.
	watch := c.ask(memberWatch)
	c.enters(t, watch)
	c.held.release(watch)
	c.answers(t, watch)
	c.input.Close()
	for _, id := range []string{first, second} {
		c.held.release(id)
		c.answers(t, id)
	}
	select {
	case err := <-c.terminal:
		if err != nil {
			t.Fatal(err)
		}
		c.terminal <- err
	case <-time.After(2 * time.Second):
		t.Fatal("Serve did not end with its calls")
	}
	c.enters(t, second)
}
