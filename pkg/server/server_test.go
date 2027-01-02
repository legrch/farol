package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
)

func server(t *testing.T) *Server {
	t.Helper()
	s, err := New(Config{
		BuildID:    "build",
		ProfileID:  "test",
		Generation: "generation",
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}
func request(id, method, body string, contextValue *wire.Context) []byte {
	data, _ := json.Marshal(wire.Request{
		Jsonrpc: "2.0",
		Id:      id,
		Method:  method,
		Params: wire.Call{
			Context: contextValue,
			Body:    json.RawMessage(body),
		},
	})
	return data
}

// Every ordinary test request uses the connection's sequenced namespace.
const testNonce = "a0000000-0000-4000-8000-000000000001"
const helloBody = `{"protocolMajor":2,"protocolMinor":0,"buildId":"build","profileId":"test"}`

// sequenced spells the wire grammar for an ordinary request independently of
// the server's parser: desktop-call:<connection nonce>:<one-based sequence>.
func sequenced(nonce string, n uint64) string {
	return "desktop-call:" + nonce + ":" + strconv.FormatUint(n, 10)
}

// seq names the n-th ordinary request on a test connection.
func seq(n uint64) string { return sequenced(testNonce, n) }

// nextID names the ordinary request the server admits next.
func nextID(s *Server) string { return seq(s.next + 1) }

// dispatch admits one frame and runs what it asks for, as Serve does for a call
// that nothing runs beside.
func (s *Server) dispatch(ctx context.Context, data []byte) wire.Response {
	response, call := s.prepareDispatch(data)
	if call != nil {
		return s.invoke(ctx, call)
	}
	return response
}

func handshake(s *Server) wire.Response {
	return s.dispatch(context.Background(), request(nextID(s), "core.handshake", helloBody, nil))
}
func TestHandshakeBeforeCommands(t *testing.T) {
	s := server(t)
	if s.dispatch(context.Background(), request(nextID(s), "core.status", `{}`, nil)).Error == nil {
		t.Fatal("unhandshaken status")
	}
	if handshake(s).Result == nil {
		t.Fatal("valid handshake refused")
	}
	for _, body := range []string{`{"protocolMajor":1,"protocolMinor":0,"buildId":"build","profileId":"test"}`, `{"protocolMajor":3,"protocolMinor":0,"buildId":"build","profileId":"test"}`, `{"protocolMajor":2,"protocolMinor":1,"buildId":"build","profileId":"test"}`, `{"protocolMajor":2,"protocolMinor":0,"buildId":"wrong","profileId":"test"}`, `{"protocolMajor":2,"protocolMinor":0,"buildId":"build","profileId":"other"}`} {
		if server(t).dispatch(context.Background(), request(seq(1), "core.handshake", body, nil)).Error == nil {
			t.Fatalf("accepted %s", body)
		}
	}
}
func TestIdentityAndAvailability(t *testing.T) {
	s := server(t)
	handshake(s)
	ctx := s.context()
	for _, method := range []string{"computer.workspace.read", "task.handoff.create", "chat.conversation.observe", "task.handoff.status"} {
		id := nextID(s)
		raw := request(id, method, `{}`, &ctx)
		if method == "task.handoff.create" || method == "chat.conversation.observe" {
			var call wire.Request
			json.Unmarshal(raw, &call)
			call.Params.OperationId = optional("exact-op")
			raw, _ = json.Marshal(call)
		}
		r := s.dispatch(context.Background(), raw)
		if r.Result == nil || r.Result.Status != "unavailable" || r.Result.RequestId != id {
			t.Fatalf("%+v", r)
		}
	}
	if s.dispatch(context.Background(), request(nextID(s), "eval", `{}`, &ctx)).Error.Code != -32601 {
		t.Fatal("unknown method admitted")
	}
	ctx.BackendGeneration = "old"
	if s.dispatch(context.Background(), request(nextID(s), "core.status", `{}`, &ctx)).Error.Code != -32002 {
		t.Fatal("stale generation admitted")
	}
	ctx = s.context()
	status := nextID(s)
	r := s.dispatch(context.Background(), request(status, "core.status", `{ }`, &ctx))
	if r.Result == nil || r.Result.Status != "ok" {
		t.Fatal(r)
	}
	if s.dispatch(context.Background(), request(status, "core.status", `{}`, &ctx)).Error == nil {
		t.Fatal("duplicate ID admitted")
	}
}
func TestMalformedAndResponseLoss(t *testing.T) {
	s := server(t)
	for _, data := range []string{`{"id":"a","id":"b"}`, `{"jsonrpc":"2.0","id":42,"method":"core.status","params":{"body":{}}}`, `{"jsonrpc":"2.0","id":"a","method":"core.status","params":{"body":{}},"extra":true}`} {
		if s.dispatch(context.Background(), []byte(data)).Error == nil {
			t.Fatalf("accepted %s", data)
		}
	}
	var in bytes.Buffer
	ipc.WriteFrame(&in, request(seq(1), "core.handshake", helloBody, nil))
	if err := server(t).Serve(context.Background(), io.NopCloser(&in), failedWriter{}); err == nil {
		t.Fatal("lost response marked success")
	}
}

type failedWriter struct{}

func (failedWriter) Write([]byte) (int, error) { return 0, errors.New("lost") }
func (failedWriter) Close() error              { return nil }
func TestRegisteredReadAndOperationIdentity(t *testing.T) {
	count := 0
	read := seq(2)
	s, err := New(Config{
		BuildID:    "build",
		ProfileID:  "test",
		Generation: "generation",
		Methods: map[string]envelope.Method{"computer.workspace.read": {Handle: func(_ context.Context, r envelope.Request) (*envelope.Outcome, error) {
			count++
			if r.RequestID != read || r.OperationID != "" {
				t.Fatal(r)
			}
			return &envelope.Outcome{
				Status: "refused",
				Code:   "workspace_not_approved",
			}, nil
		}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	handshake(s)
	ctx := s.context()
	data := request(read, "computer.workspace.read", `{}`, &ctx)
	if r := s.dispatch(context.Background(), data); r.Result.Status != "refused" || count != 1 {
		t.Fatal(r, count)
	}
	if s.dispatch(context.Background(), data).Error == nil || count != 1 {
		t.Fatal("duplicate dispatch")
	}
}

func TestServeCancellationInterruptsIdleInput(t *testing.T) {
	in, producer := io.Pipe()
	defer producer.Close()
	out := &closedWriter{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	terminal := make(chan error, 1)
	started := make(chan struct{})
	go func() {
		terminal <- serverForCancellation().Serve(ctx, &observedReader{
			ReadCloser: in,
			started:    started,
		}, out)
	}()
	<-started
	cancel()
	select {
	case err := <-terminal:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancellation: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("idle read retained after cancellation")
	}
	if !out.closed {
		t.Fatal("owned output not closed")
	}
}

func TestServeCancellationInterruptsBlockedOutput(t *testing.T) {
	var input bytes.Buffer
	if err := ipc.WriteFrame(&input, request(seq(1), "core.handshake", helloBody, nil)); err != nil {
		t.Fatal(err)
	}
	consumer, out := io.Pipe()
	defer consumer.Close()
	started := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	terminal := make(chan error, 1)
	go func() {
		terminal <- serverForCancellation().Serve(ctx, io.NopCloser(&input), &observedWriter{
			PipeWriter: out,
			started:    started,
		})
	}()
	<-started
	cancel()
	select {
	case err := <-terminal:
		if err == nil {
			t.Fatal("undelivered response reported success")
		}
	case <-time.After(time.Second):
		t.Fatal("blocked write retained after cancellation")
	}
}
func serverForCancellation() *Server {
	s, _ := New(Config{
		BuildID:    "build",
		ProfileID:  "test",
		Generation: "generation",
	})
	return s
}

type closedWriter struct {
	closed bool
}

func (*closedWriter) Write(p []byte) (int, error) { return len(p), nil }
func (w *closedWriter) Close() error              { w.closed = true; return nil }

type observedWriter struct {
	*io.PipeWriter
	started chan struct{}
}

func (w *observedWriter) Write(p []byte) (int, error) { close(w.started); return w.PipeWriter.Write(p) }

type observedReader struct {
	io.ReadCloser
	started chan struct{}
}

func (r *observedReader) Read(p []byte) (int, error) { close(r.started); return r.ReadCloser.Read(p) }

func TestHandshakeEquivalentIntegerSpellings(t *testing.T) {
	for _, number := range []string{"2", "2.0", "2e0", "20e-1", "2.00000000000000001", "1.99999999999999999"} {
		response := server(t).dispatch(context.Background(), request(seq(1), "core.handshake", `{"protocolMajor":`+number+`,"protocolMinor":0.0,"buildId":"build","profileId":"test"}`, nil))
		if response.Result == nil || response.Result.Status != "ok" {
			t.Fatalf("%s: %+v", number, response)
		}
	}
}

// The lifetime attempt budget is gone; a peer that only sends requests
// refused before any owner runs is cut off after a short consecutive bound,
// and any admitted request resets it.
func TestServeBoundsConsecutiveInvalidRequests(t *testing.T) {
	bound := wire.MaxConsecutiveInvalidRequests
	ctx := &wire.Context{
		ProfileId:         "test",
		BackendGeneration: "generation",
	}
	for _, invalid := range []struct {
		name  string
		frame func(i int) []byte
	}{
		{"malformed", func(int) []byte { return []byte(`{}`) }},
		{"unsequenced", func(i int) []byte { return request(fmt.Sprintf("status-%d", i), "core.status", `{}`, ctx) }},
		{"replayed", func(int) []byte { return request(seq(1), "core.status", `{}`, ctx) }},
		{"skipped", func(i int) []byte { return request(seq(uint64(i)+3), "core.status", `{}`, ctx) }},
	} {
		t.Run(invalid.name, func(t *testing.T) {
			var frames bytes.Buffer
			_ = ipc.WriteFrame(&frames, request(seq(1), "core.handshake", helloBody, nil))
			for i := 0; i < bound+1; i++ {
				_ = ipc.WriteFrame(&frames, invalid.frame(i))
			}
			input := bytes.NewReader(frames.Bytes())
			out := &bufferWriter{}
			err := server(t).Serve(context.Background(), io.NopCloser(input), out)
			if err == nil || err.Error() != "consecutive invalid request bound exhausted" {
				t.Fatalf("bound: %v", err)
			}
			if input.Len() == 0 {
				t.Fatal("read a frame after the consecutive invalid bound")
			}
			count := 0
			for out.Len() > 0 {
				raw, err := ipc.ReadFrame(out)
				if err != nil {
					t.Fatal(err)
				}
				var response wire.Response
				if err := json.Unmarshal(raw, &response); err != nil {
					t.Fatal(err)
				}
				if count > 0 && response.Error == nil {
					t.Fatalf("invalid request admitted: %+v", response)
				}
				count++
			}
			if count != bound+1 {
				t.Fatalf("responses: %d", count)
			}
		})
	}
	t.Run("reset by an admitted request", func(t *testing.T) {
		var frames bytes.Buffer
		_ = ipc.WriteFrame(&frames, request(seq(1), "core.handshake", helloBody, nil))
		sequence := uint64(1)
		for round := 0; round < 3; round++ {
			for i := 0; i < bound-1; i++ {
				_ = ipc.WriteFrame(&frames, []byte(`{}`))
			}
			sequence++
			_ = ipc.WriteFrame(&frames, request(seq(sequence), "core.status", `{}`, ctx))
		}
		if err := server(t).Serve(context.Background(), io.NopCloser(&frames), &bufferWriter{}); err != nil {
			t.Fatalf("interleaved invalid requests ended a valid stream: %v", err)
		}
	})
}

type bufferWriter struct {
	bytes.Buffer
}

func (*bufferWriter) Close() error { return nil }

func TestServeBoundsOwnerOutputBeforeEncoding(t *testing.T) {
	for _, data := range []json.RawMessage{json.RawMessage(`"` + strings.Repeat("a", ipc.MaxFrameBytes) + `"`), json.RawMessage(`"` + strings.Repeat("<", 262144) + `"`)} {
		var frames bytes.Buffer
		_ = ipc.WriteFrame(&frames, request(seq(1), "core.handshake", helloBody, nil))
		_ = ipc.WriteFrame(&frames, request(seq(2), "computer.workspace.read", `{}`, &wire.Context{
			ProfileId:         "test",
			BackendGeneration: "generation",
		}))
		_ = ipc.WriteFrame(&frames, request(seq(3), "core.status", `{}`, &wire.Context{
			ProfileId:         "test",
			BackendGeneration: "generation",
		}))
		s, err := New(Config{
			BuildID:    "build",
			ProfileID:  "test",
			Generation: "generation",
			Methods: map[string]envelope.Method{"computer.workspace.read": {Handle: func(context.Context, envelope.Request) (*envelope.Outcome, error) {
				return &envelope.Outcome{
					Status: "ok",
					Data:   data,
				}, nil
			}}},
		})
		if err != nil {
			t.Fatal(err)
		}
		out := &bufferWriter{}
		if err := s.Serve(context.Background(), io.NopCloser(&frames), out); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 3; i++ {
			raw, err := ipc.ReadFrame(out)
			if err != nil {
				t.Fatal(err)
			}
			var response wire.Response
			if err := json.Unmarshal(raw, &response); err != nil {
				t.Fatal(err)
			}
			if i == 1 {
				if response.Result == nil || response.Result.Status != "unknown" || response.Result.Data != nil || response.Result.Code == nil || *response.Result.Code != "owner_output_bound" {
					t.Fatalf("bounded owner: %+v", response)
				}
			} else if response.Result == nil || response.Result.Status != "ok" {
				t.Fatalf("unrelated response: %+v", response)
			}
		}
	}
}

func TestServeNormalEOFClosesOwnedOutput(t *testing.T) {
	in, producer := io.Pipe()
	_ = producer.Close()
	consumer, out := io.Pipe()
	defer consumer.Close()
	eof := make(chan error, 1)
	go func() { _, err := io.ReadAll(consumer); eof <- err }()
	if err := server(t).Serve(context.Background(), in, out); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-eof:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("owned output retained after EOF")
	}
}

func TestServeHeaderOnlyTruncation(t *testing.T) {
	output := &closedWriter{}
	err := server(t).Serve(context.Background(), io.NopCloser(bytes.NewReader([]byte{0, 0, 0, 3})), output)
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("header-only truncation: %v", err)
	}
	if !output.closed {
		t.Fatal("owned output retained after truncation")
	}
}

func TestCanonicalMethodOperationIdentity(t *testing.T) {
	for _, test := range []struct {
		name   string
		effect bool
	}{{"task.handoff.create", true}, {"chat.conversation.observe", true}, {"computer.workspace.read", false}, {"task.handoff.status", false}} {
		for _, hasOperation := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/operation=%t", test.name, hasOperation), func(t *testing.T) {
				calls := 0
				probe := seq(2)
				s, err := New(Config{
					BuildID:    "build",
					ProfileID:  "test",
					Generation: "generation",
					Methods: map[string]envelope.Method{test.name: {Handle: func(_ context.Context, r envelope.Request) (*envelope.Outcome, error) {
						calls++
						if r.RequestID != probe {
							t.Fatal(r)
						}
						if hasOperation && r.OperationID != "exact-operation-1" {
							t.Fatal(r)
						}
						return &envelope.Outcome{Status: "ok"}, nil
					}}},
				})
				if err != nil {
					t.Fatal(err)
				}
				handshake(s)
				bound := s.context()
				call := wire.Call{
					Context: &bound,
					Body:    json.RawMessage(`{}`),
				}
				if hasOperation {
					id := "exact-operation-1"
					call.OperationId = &id
				}
				raw, _ := json.Marshal(wire.Request{
					Jsonrpc: "2.0",
					Id:      probe,
					Method:  test.name,
					Params:  call,
				})
				response := s.dispatch(context.Background(), raw)
				if test.effect != hasOperation {
					if response.Error == nil || response.Error.Code != -32602 || calls != 0 {
						t.Fatalf("missing/extra identity dispatched: %+v calls=%d", response, calls)
					}
				} else {
					if response.Result == nil || response.Result.Status != "ok" || response.Result.RequestId != probe || calls != 1 {
						t.Fatalf("valid identity: %+v calls=%d", response, calls)
					}
					if hasOperation && (response.Result.OperationId == nil || *response.Result.OperationId != "exact-operation-1") {
						t.Fatal("operation identity lost")
					}
				}
			})
		}
	}
}

func TestOperationIdentityBeforeAvailability(t *testing.T) {
	for _, test := range []struct {
		method    string
		operation *string
	}{{"computer.workspace.read", optional("op")}, {"task.handoff.status", optional("op")}, {"task.handoff.create", nil}, {"chat.conversation.observe", nil}} {
		s := server(t)
		handshake(s)
		bound := s.context()
		raw, _ := json.Marshal(wire.Request{
			Jsonrpc: "2.0",
			Id:      nextID(s),
			Method:  test.method,
			Params: wire.Call{
				Context:     &bound,
				OperationId: test.operation,
				Body:        json.RawMessage(`{}`),
			},
		})
		if response := s.dispatch(context.Background(), raw); response.Error == nil || response.Error.Code != -32602 {
			t.Fatalf("%s: malformed identity admitted %+v", test.method, response)
		}
	}
}

type captureWriter struct {
	bytes.Buffer
}

func (*captureWriter) Close() error { return nil }
func TestMalformedOwnerOutputIsContained(t *testing.T) {
	for _, bad := range []envelope.Outcome{{Status: "invalid"}, {
		Status: "ok",
		Data:   json.RawMessage(`{`),
	}, {
		Status: "ok",
		Code:   "bad\ncode",
	}, {
		Status: "ok",
		Data:   json.RawMessage(`"\ud800"`),
	}, {
		Status: "ok",
		Data:   json.RawMessage(`{"x":1,"x":2}`),
	}} {
		calls := 0
		s, err := New(Config{
			BuildID:    "build",
			ProfileID:  "test",
			Generation: "generation",
			Methods:    map[string]envelope.Method{"task.handoff.create": {Handle: func(context.Context, envelope.Request) (*envelope.Outcome, error) { calls++; return &bad, nil }}},
		})
		if err != nil {
			t.Fatal(err)
		}
		var input bytes.Buffer
		ipc.WriteFrame(&input, request(seq(1), "core.handshake", helloBody, nil))
		bound := s.context()
		effect, _ := json.Marshal(wire.Request{
			Jsonrpc: "2.0",
			Id:      seq(2),
			Method:  "task.handoff.create",
			Params: wire.Call{
				Context:     &bound,
				OperationId: optional("exact-op"),
				Body:        json.RawMessage(`{}`),
			},
		})
		ipc.WriteFrame(&input, effect)
		ipc.WriteFrame(&input, request(seq(3), "core.status", `{}`, &bound))
		output := &captureWriter{}
		if err := s.Serve(context.Background(), io.NopCloser(&input), output); err != nil {
			t.Fatalf("optional owner closed pipe: %v", err)
		}
		for index := 0; index < 3; index++ {
			raw, err := ipc.ReadFrame(&output.Buffer)
			if err != nil {
				t.Fatal(err)
			}
			var result wire.Response
			if err := json.Unmarshal(raw, &result); err != nil {
				t.Fatal(err)
			}
			if index == 1 {
				if result.Result == nil || result.Result.Status != "unknown" || result.Result.Code == nil || *result.Result.Code != "owner_output_invalid" || result.Result.RequestId != seq(2) || result.Result.Context != bound || result.Id == nil || *result.Id != seq(2) || result.Result.OperationId == nil || *result.Result.OperationId != "exact-op" || len(result.Result.Data) != 0 {
					t.Fatalf("uncorrelated invalid owner: %+v", result)
				}
			} else if result.Result == nil || result.Result.Status != "ok" {
				t.Fatalf("unrelated reply lost: %+v", result)
			}
		}
		if calls != 1 {
			t.Fatalf("owner replayed %d times", calls)
		}
	}
}

// In-memory framed server fixtures only; no native process, socket or provider.

func readResponses(t *testing.T, out *bufferWriter) []wire.Response {
	t.Helper()
	var responses []wire.Response
	for out.Len() > 0 {
		raw, err := ipc.ReadFrame(out)
		if err != nil {
			t.Fatal(err)
		}
		var response wire.Response
		if err := json.Unmarshal(raw, &response); err != nil {
			t.Fatal(err)
		}
		responses = append(responses, response)
	}
	return responses
}

// One connection serves far more than the former 4096-request lifetime cap,
// reads and effects alike, while the server keeps only its sequence state.
func TestServeHasNoLifetimeRequestCap(t *testing.T) {
	const requests = 12000
	var reads, effects atomic.Int32
	s, err := New(Config{
		BuildID:    "build",
		ProfileID:  "test",
		Generation: "generation",
		Methods: map[string]envelope.Method{
			"computer.workspace.read": {Handle: func(context.Context, envelope.Request) (*envelope.Outcome, error) {
				reads.Add(1)
				return &envelope.Outcome{Status: "ok"}, nil
			}},
			"task.handoff.create": {Handle: func(_ context.Context, r envelope.Request) (*envelope.Outcome, error) {
				effects.Add(1)
				return &envelope.Outcome{Status: "ok"}, nil
			}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := s.context()
	var frames bytes.Buffer
	_ = ipc.WriteFrame(&frames, request(seq(1), "core.handshake", helloBody, nil))
	for i := uint64(2); i <= requests+1; i++ {
		call := wire.Call{
			Context: &ctx,
			Body:    json.RawMessage(`{}`),
		}
		method := "computer.workspace.read"
		if i%2 == 0 {
			method = "task.handoff.create"
			call.OperationId = optional(fmt.Sprintf("operation-%d", i))
		}
		raw, _ := json.Marshal(wire.Request{
			Jsonrpc: "2.0",
			Id:      seq(i),
			Method:  method,
			Params:  call,
		})
		_ = ipc.WriteFrame(&frames, raw)
	}
	out := &bufferWriter{}
	if err := s.Serve(context.Background(), io.NopCloser(&frames), out); err != nil {
		t.Fatalf("connection ended before EOF: %v", err)
	}
	responses := readResponses(t, out)
	if len(responses) != requests+1 {
		t.Fatalf("responses: %d", len(responses))
	}
	for i, response := range responses {
		if response.Result == nil || response.Result.Status != "ok" || response.Result.RequestId != seq(uint64(i)+1) {
			t.Fatalf("response %d: %+v", i, response)
		}
	}
	if reads.Load() != requests/2 || effects.Load() != requests/2 {
		t.Fatalf("owner calls: reads=%d effects=%d", reads.Load(), effects.Load())
	}
	if s.nonce != testNonce || s.next != requests+1 || len(s.polls) != 0 {
		t.Fatalf("state is not constant: nonce=%q next=%d polls=%v", s.nonce, s.next, s.polls)
	}
}

func TestOrdinarySequenceRefusals(t *testing.T) {
	const other = "a0000000-0000-4000-8000-000000000002"
	for _, test := range []struct {
		name    string
		id      string
		message string
	}{
		{"duplicate", seq(2), "invalid request sequence"},
		{"older", seq(1), "invalid request sequence"},
		{"gap", seq(4), "invalid request sequence"},
		{"zero", "desktop-call:" + testNonce + ":0", "unsequenced request ID"},
		{"leading-zero", "desktop-call:" + testNonce + ":03", "unsequenced request ID"},
		{"overflow", "desktop-call:" + testNonce + ":18446744073709551616", "invalid request sequence"},
		{"foreign-nonce", sequenced(other, 3), "invalid request sequence"},
		{"malformed-nonce", "desktop-call:not-a-nonce:3", "unsequenced request ID"},
		{"uuid", "4f1c6c8e-8d1e-4c4e-9a52-6c1b7e9f0a11", "unsequenced request ID"},
		{"poll-lane-for-ordinary-call", "desktop-poll-browser:" + testNonce + ":1", "invalid ordered poll"},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls := 0
			s, err := New(Config{
				BuildID:    "build",
				ProfileID:  "test",
				Generation: "generation",
				Methods: map[string]envelope.Method{"task.handoff.create": {Handle: func(context.Context, envelope.Request) (*envelope.Outcome, error) {
					calls++
					return &envelope.Outcome{Status: "ok"}, nil
				}}},
			})
			if err != nil {
				t.Fatal(err)
			}
			handshake(s)
			ctx := s.context()
			effect := func(id string) wire.Response {
				raw, _ := json.Marshal(wire.Request{
					Jsonrpc: "2.0",
					Id:      id,
					Method:  "task.handoff.create",
					Params: wire.Call{
						Context:     &ctx,
						OperationId: optional("operation"),
						Body:        json.RawMessage(`{}`),
					},
				})
				return s.dispatch(context.Background(), raw)
			}
			if response := effect(seq(2)); response.Result == nil || response.Result.Status != "ok" {
				t.Fatalf("first effect refused: %+v", response)
			}
			response := effect(test.id)
			if response.Error == nil || response.Error.Code != -32600 || response.Error.Message != test.message || calls != 1 {
				t.Fatalf("refusal: %+v calls=%d", response, calls)
			}
			// A refused sequence consumes nothing: the exact next one still runs.
			if response := effect(seq(3)); response.Result == nil || response.Result.Status != "ok" || calls != 2 {
				t.Fatalf("next sequence refused after a refusal: %+v", response)
			}
			if s.nonce != testNonce || s.next != 3 {
				t.Fatalf("state: nonce=%q next=%d", s.nonce, s.next)
			}
		})
	}
}

// A sequence is consumed when admitted, before handshake, context, method or
// identity checks: the refused request is never resendable and the stream
// does not stall behind it.
func TestRefusedAdmittedRequestConsumesItsSequence(t *testing.T) {
	s := server(t)
	if response := s.dispatch(context.Background(), request(seq(1), "core.status", `{}`, nil)); response.Error == nil || response.Error.Code != -32001 {
		t.Fatalf("status before handshake: %+v", response)
	}
	if response := s.dispatch(context.Background(), request(seq(2), "core.handshake", helloBody, nil)); response.Result == nil {
		t.Fatalf("handshake after a refused first request: %+v", response)
	}
	ctx := s.context()
	stale := ctx
	stale.BackendGeneration = "old"
	if response := s.dispatch(context.Background(), request(seq(3), "core.status", `{}`, &stale)); response.Error == nil || response.Error.Code != -32002 {
		t.Fatalf("stale context: %+v", response)
	}
	for _, id := range []string{seq(3), seq(5)} {
		if response := s.dispatch(context.Background(), request(id, "core.status", `{}`, &ctx)); response.Error == nil || response.Error.Message != "invalid request sequence" {
			t.Fatalf("%s admitted: %+v", id, response)
		}
	}
	if response := s.dispatch(context.Background(), request(seq(4), "core.status", `{}`, &ctx)); response.Result == nil || response.Result.Status != "ok" {
		t.Fatalf("stream stalled behind a refused request: %+v", response)
	}
}

func TestOrdinarySequenceCannotWrap(t *testing.T) {
	s := server(t)
	handshake(s)
	ctx := s.context()
	s.next = ^uint64(0) - 1
	last := "desktop-call:" + testNonce + ":18446744073709551615"
	if response := s.dispatch(context.Background(), request(last, "core.status", `{}`, &ctx)); response.Result == nil {
		t.Fatal("last uint64 sequence refused")
	}
	for _, id := range []string{last, "desktop-call:" + testNonce + ":18446744073709551616", seq(1)} {
		if response := s.dispatch(context.Background(), request(id, "core.status", `{}`, &ctx)); response.Error == nil {
			t.Fatalf("wrapped/replayed sequence admitted: %s", id)
		}
	}
}

// Each connection gets a fresh Server: a reconnect starts at sequence 1 under
// a new nonce and cannot continue, or replay into, the previous connection.
func TestReconnectStartsAFreshSequence(t *testing.T) {
	first := server(t)
	handshake(first)
	ctx := first.context()
	for i := 0; i < 3; i++ {
		if response := first.dispatch(context.Background(), request(nextID(first), "core.status", `{}`, &ctx)); response.Result == nil {
			t.Fatal("first connection refused")
		}
	}
	const nonce = "a0000000-0000-4000-8000-000000000003"
	second := server(t)
	for _, id := range []string{seq(5), seq(1)} {
		// The old nonce cannot continue on the new connection; the first
		// sequenced ID adopts the connection nonce, so seq(1) does here.
		response := second.dispatch(context.Background(), request(id, "core.handshake", helloBody, nil))
		if id == seq(5) && response.Error == nil {
			t.Fatal("continued the previous sequence on a new connection")
		}
		if id == seq(1) && response.Result == nil {
			t.Fatalf("fresh connection handshake refused: %+v", response)
		}
	}
	third := server(t)
	if response := third.dispatch(context.Background(), request(sequenced(nonce, 1), "core.handshake", helloBody, nil)); response.Result == nil {
		t.Fatal("fresh nonce refused")
	}
	if response := third.dispatch(context.Background(), request(seq(2), "core.status", `{}`, &ctx)); response.Error == nil || response.Error.Message != "invalid request sequence" {
		t.Fatalf("previous connection's nonce admitted: %+v", response)
	}
	if response := third.dispatch(context.Background(), request(sequenced(nonce, 2), "core.status", `{}`, &ctx)); response.Result == nil {
		t.Fatal("fresh connection did not continue its own sequence")
	}
}

// A protocol 1.0 peer sends caller-chosen IDs: it is refused before the
// handshake is evaluated, with a classified fault, and never reaches an owner.
// A 2.0 sequenced handshake declaring major 1 gets the identity refusal.
func TestProtocolOnePeerIsRefused(t *testing.T) {
	s := server(t)
	legacy := `{"protocolMajor":1,"protocolMinor":0,"buildId":"build","profileId":"test"}`
	response := s.dispatch(context.Background(), request("4f1c6c8e-8d1e-4c4e-9a52-6c1b7e9f0a11", "core.handshake", legacy, nil))
	if response.Error == nil || response.Error.Code != -32600 || response.Error.Message != "unsequenced request ID" || s.connected || s.nonce != "" {
		t.Fatalf("protocol 1.0 handshake: %+v", response)
	}
	response = s.dispatch(context.Background(), request(seq(1), "core.handshake", legacy, nil))
	if response.Error == nil || response.Error.Code != -32003 || s.connected {
		t.Fatalf("major 1 identity: %+v", response)
	}
}

// A long-running owner keeps its original correlation while far more
// requests than the former cap pass it on the same connection.
func TestInFlightRequestSurvivesLaterSequences(t *testing.T) {
	held := make(chan struct{})
	started := make(chan struct{}, 1)
	f := concurrentServer(t, func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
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
	original := f.id()
	f.send(t, request(original, "computer.workspace.read", `{}`, &ctx))
	<-started
	for i := 0; i < 5000; i++ {
		id := f.id()
		f.send(t, request(id, "core.status", `{}`, &ctx))
		if response := f.read(t); response.Result == nil || response.Result.RequestId != id {
			t.Fatalf("later request %d: %+v", i, response)
		}
	}
	close(held)
	if response := f.read(t); response.Result == nil || response.Result.RequestId != original || response.Result.Status != "ok" {
		t.Fatalf("lost the in-flight response: %+v", response)
	}
}

// Poll lanes share the connection nonce adopted by the sequenced handshake.
const idleNonce = testNonce
const idleHealthBody = `{"binding":{"buildId":"build","profileId":"test","backendGeneration":"generation","runtimeId":"runtime","connectorGeneration":"1"},"expectedInstanceId":"instance"}`

// idleHealthRequest is what the played owner reads of that body.
type idleHealthRequest struct {
	Binding            json.RawMessage `json:"binding"`
	ExpectedInstanceID string          `json:"expectedInstanceId"`
	Snapshot           *struct {
		SnapshotAtMillis string `json:"snapshotAtMillis"`
	} `json:"snapshot"`
}

// In-memory framed server fixture only; no native process, socket or provider.
func idleServer(t *testing.T) *Server {
	t.Helper()
	s, err := New(Config{
		BuildID:    "build",
		ProfileID:  "test",
		Generation: "generation",
		Methods: map[string]envelope.Method{
			"chat.browser.next": {
				Lane: envelope.Lane{
					Name: "browser",
					Body: "BrowserNext",
				},
				Handle: func(context.Context, envelope.Request) (*envelope.Outcome, error) {
					return &envelope.Outcome{
						Status: "ok",
						Data:   json.RawMessage(`{"command":null}`),
					}, nil
				},
			},
			"computer.settings.document.next": {
				Lane: envelope.Lane{
					Name: "settings",
					Body: "SettingsDocumentNext",
				},
				Handle: func(context.Context, envelope.Request) (*envelope.Outcome, error) {
					return &envelope.Outcome{
						Status: "ok",
						Data:   json.RawMessage(`{"command":null}`),
					}, nil
				},
			},
			"computer.connector.health": {
				Lane: envelope.Lane{
					Name: "health",
					Body: "ComputerConnectorHealthRequest",
				},
				Handle: func(_ context.Context, request envelope.Request) (*envelope.Outcome, error) {
					var original idleHealthRequest
					if err := json.Unmarshal(request.Body, &original); err != nil {
						return nil, err
					}
					state := map[string]any{
						"binding":            original.Binding,
						"expectedInstanceId": original.ExpectedInstanceID,
						"state":              "unobserved",
						"reason":             "missing_snapshot",
						"localReady":         false,
					}
					if original.Snapshot != nil {
						state["sampleAtMillis"] = original.Snapshot.SnapshotAtMillis
					}
					data, err := json.Marshal(state)
					return &envelope.Outcome{
						Status: "ok",
						Data:   data,
					}, err
				},
			},
			"core.retirement.prepare": {Handle: func(context.Context, envelope.Request) (*envelope.Outcome, error) {
				return &envelope.Outcome{
					Status: "ok",
					Data:   json.RawMessage(`{}`),
				}, nil
			}},
			"core.retirement.ack": {Handle: func(context.Context, envelope.Request) (*envelope.Outcome, error) {
				return &envelope.Outcome{
					Status: "ok",
					Data:   json.RawMessage(`{}`),
				}, nil
			}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestALaneBelongsToOneRead(t *testing.T) {
	handle := func(context.Context, envelope.Request) (*envelope.Outcome, error) {
		return &envelope.Outcome{Status: "ok"}, nil
	}
	lane := func(name, body string) envelope.Method {
		return envelope.Method{
			Lane: envelope.Lane{
				Name: name,
				Body: body,
			},
			Handle: handle,
		}
	}
	for refused, methods := range map[string]map[string]envelope.Method{
		"shared": {
			"chat.browser.next":         lane("health", "BrowserNext"),
			"computer.connector.health": lane("health", "BrowserNext"),
		},
		"without shape": {"chat.browser.next": lane("browser", "")},
		"without name":  {"chat.browser.next": lane("", "BrowserNext")},
		"unreadable":    {"chat.browser.next": lane("browser:next", "BrowserNext")},
		"of an effect":  {"task.handoff.create": lane("browser", "BrowserNext")},
	} {
		if s, err := New(Config{
			BuildID:    "build",
			ProfileID:  "test",
			Generation: "generation",
			Methods:    methods,
		}); s != nil || err == nil {
			t.Error("lane accepted", refused)
		}
	}
	// A method without a lane is not reached through one, whatever the name.
	s, err := New(Config{
		BuildID:    "build",
		ProfileID:  "test",
		Generation: "generation",
		Methods:    map[string]envelope.Method{"chat.browser.next": {Handle: handle}},
	})
	if err != nil {
		t.Fatal(err)
	}
	handshake(s)
	ctx := s.context()
	if response := s.dispatch(context.Background(), request("desktop-poll-browser:"+idleNonce+":1", "chat.browser.next", `{"deadlineMillis":"1"}`, &ctx)); response.Error == nil {
		t.Fatal("a method without a lane took a place in one")
	}
}

func TestHealthPollRetainsBoundedHistoryAndRejectsForgedReads(t *testing.T) {
	s := idleServer(t)
	ctx := s.context()
	var frames bytes.Buffer
	appendFrame := func(raw []byte) {
		t.Helper()
		if err := ipc.WriteFrame(&frames, raw); err != nil {
			t.Fatal(err)
		}
	}
	appendFrame(request(seq(1), "core.handshake", helloBody, nil))
	body := idleHealthBody
	for i := 1; i <= 5000; i++ {
		appendFrame(request(fmt.Sprintf("desktop-poll-health:%s:%d", idleNonce, i), "computer.connector.health", body, &ctx))
	}
	appendFrame(request(seq(2), "core.status", `{}`, &ctx))
	out := &bufferWriter{}
	if err := s.Serve(context.Background(), io.NopCloser(&frames), out); err != nil {
		t.Fatal(err)
	}
	if s.next != 2 || len(s.polls) != 1 || s.polls["health"] != 5000 {
		t.Fatalf("health poll state not constant: next=%d polls=%v", s.next, s.polls)
	}
	for _, item := range []struct {
		id     string
		method string
		body   string
	}{
		{fmt.Sprintf("desktop-poll-health:%s:5000", idleNonce), "computer.connector.health", body},
		{fmt.Sprintf("desktop-poll-health:%s:5001", idleNonce), "core.retirement.prepare", body},
		{fmt.Sprintf("desktop-poll-health:%s:5001", idleNonce), "computer.connector.health", `{}`},
	} {
		if response := s.dispatch(context.Background(), request(item.id, item.method, item.body, &ctx)); response.Error == nil {
			t.Fatalf("forged health poll admitted: %+v", item)
		}
	}
	if response := s.dispatch(context.Background(), request(fmt.Sprintf("desktop-poll-health:%s:5001", idleNonce), "computer.connector.health", body, &ctx)); response.Result == nil {
		t.Fatal("invalid requests consumed the next health sequence")
	}
}

func TestIdlePollLifetimeRetainsBoundedHistoryAndRetirement(t *testing.T) {
	s := idleServer(t)
	ctx := s.context()
	var frames bytes.Buffer
	appendFrame := func(raw []byte) {
		t.Helper()
		if err := ipc.WriteFrame(&frames, raw); err != nil {
			t.Fatal(err)
		}
	}
	appendFrame(request(seq(1), "core.handshake", helloBody, nil))
	for i := 1; i <= 6000; i++ {
		for _, poll := range []struct {
			lane   string
			method string
			body   string
		}{{"browser", "chat.browser.next", `{"deadlineMillis":"1"}`}, {"settings", "computer.settings.document.next", `{"after":"0","deadlineMillis":"1"}`}} {
			appendFrame(request(fmt.Sprintf("desktop-poll-%s:%s:%d", poll.lane, idleNonce, i), poll.method, poll.body, &ctx))
		}
	}
	// An effect still gets its unchanged operation ID; its replayed sequence is refused.
	var retire wire.Request
	if err := json.Unmarshal(request(seq(2), "core.retirement.prepare", `{}`, &ctx), &retire); err != nil {
		t.Fatal(err)
	}
	retire.Params.OperationId = optional("original-retirement")
	data, err := json.Marshal(retire)
	if err != nil {
		t.Fatal(err)
	}
	appendFrame(data)
	appendFrame(data)
	out := &bufferWriter{}
	if err := s.Serve(context.Background(), io.NopCloser(bytes.NewReader(frames.Bytes())), out); err != nil {
		t.Fatal(err)
	}
	count := 0
	for out.Len() > 0 {
		raw, err := ipc.ReadFrame(out)
		if err != nil {
			t.Fatal(err)
		}
		var response wire.Response
		if err := json.Unmarshal(raw, &response); err != nil {
			t.Fatal(err)
		}
		count++
		if count == 12003 {
			if response.Error == nil || response.Error.Message != "invalid request sequence" {
				t.Fatal("retirement replay admitted")
			}
		} else if response.Result == nil || response.Result.Status != "ok" {
			t.Fatalf("response %d: %+v", count, response)
		}
	}
	if count != 12003 || s.next != 2 || len(s.polls) != 2 {
		t.Fatalf("unbounded/lost state: responses=%d ordinary=%d polls=%d", count, s.next, len(s.polls))
	}
}

func TestOrderedPollCannotReplayCrossContextOrCarryAnEffect(t *testing.T) {
	s := idleServer(t)
	handshake(s)
	ctx := s.context()
	id := "desktop-poll-browser:" + idleNonce + ":1"
	if response := s.dispatch(context.Background(), request(id, "chat.browser.next", `{"deadlineMillis":"1"}`, &ctx)); response.Result == nil {
		t.Fatal("first poll refused")
	}
	for _, item := range []struct {
		id      string
		method  string
		body    string
		context wire.Context
	}{
		{id, "chat.browser.next", `{"deadlineMillis":"1"}`, ctx},
		{"desktop-poll-browser:" + idleNonce + ":3", "chat.browser.next", `{"deadlineMillis":"1"}`, ctx},
		{"desktop-poll-browser:" + idleNonce + ":2", "core.status", `{}`, ctx},
		{"desktop-poll-browser:" + idleNonce + ":2", "chat.browser.next", `{"deadlineMillis":"1"}`, wire.Context{
			ProfileId:         "test",
			BackendGeneration: "stale",
		}},
		{"desktop-poll-browser:" + idleNonce + ":2", "chat.browser.next", `{}`, ctx},
		{"desktop-poll-browser:a0000000-0000-4000-8000-000000000002:2", "chat.browser.next", `{"deadlineMillis":"1"}`, ctx},
	} {
		if response := s.dispatch(context.Background(), request(item.id, item.method, item.body, &item.context)); response.Error == nil {
			t.Fatalf("invalid poll admitted: %+v", item)
		}
	}
	var forged wire.Request
	json.Unmarshal(request("desktop-poll-browser:"+idleNonce+":2", "chat.browser.next", `{"deadlineMillis":"1"}`, &ctx), &forged)
	forged.Params.OperationId = optional("not-read-only")
	raw, _ := json.Marshal(forged)
	if response := s.dispatch(context.Background(), raw); response.Error == nil {
		t.Fatal("effect correlation admitted as a poll")
	}
	if response := s.dispatch(context.Background(), request("desktop-poll-browser:"+idleNonce+":2", "chat.browser.next", `{"deadlineMillis":"1"}`, &ctx)); response.Result == nil {
		t.Fatal("invalid attempts consumed the valid sequence")
	}
}

func TestHealthReadLifetimeRetainsBoundedHistoryAndRetirement(t *testing.T) {
	s := idleServer(t)
	ctx := s.context()
	var frames bytes.Buffer
	appendFrame := func(raw []byte) {
		t.Helper()
		if err := ipc.WriteFrame(&frames, raw); err != nil {
			t.Fatal(err)
		}
	}
	appendFrame(request(seq(1), "core.handshake", helloBody, nil))
	const reads = 6001
	for i := 1; i <= reads; i++ {
		body := idleHealthBody
		if i%2 == 0 {
			body = idleHealthBody[:len(idleHealthBody)-1] + `,"snapshot":{"snapshotAtMillis":"9007199254740993","runtimeInstanceId":"instance","runtimeStartedAtMillis":"1","runtimeLifecycle":"running","runtimeLimited":false,"live":true,"ready":true,"truncated":false}}`
		}
		appendFrame(request(fmt.Sprintf("desktop-poll-health:%s:%d", idleNonce, i), "computer.connector.health", body, &ctx))
	}
	for index, method := range []string{"core.retirement.prepare", "core.retirement.ack"} {
		var original wire.Request
		if err := json.Unmarshal(request(seq(uint64(index)+2), method, `{}`, &ctx), &original); err != nil {
			t.Fatal(err)
		}
		original.Params.OperationId = optional("original-" + method)
		raw, err := json.Marshal(original)
		if err != nil {
			t.Fatal(err)
		}
		appendFrame(raw)
		appendFrame(raw)
	}
	appendFrame(request(seq(4), "core.status", `{}`, &ctx))
	out := &bufferWriter{}
	if err := s.Serve(context.Background(), io.NopCloser(&frames), out); err != nil {
		t.Fatal(err)
	}
	count := 0
	for out.Len() > 0 {
		raw, err := ipc.ReadFrame(out)
		if err != nil {
			t.Fatal(err)
		}
		var response wire.Response
		if err := json.Unmarshal(raw, &response); err != nil {
			t.Fatal(err)
		}
		count++
		switch count {
		case reads + 3, reads + 5:
			if response.Error == nil || response.Error.Message != "invalid request sequence" {
				t.Fatalf("effect/control replay admitted: %+v", response)
			}
		default:
			if response.Result == nil || response.Result.Status != "ok" {
				t.Fatalf("response %d: %+v", count, response)
			}
			if count > 1 && count <= reads+1 && wire.Validate("ComputerConnectorHealthState", response.Result.Data) != nil {
				t.Fatalf("invalid framed health response %d", count)
			}
			if count > 1 && count <= reads+1 {
				var state struct {
					SampleAtMillis *string `json:"sampleAtMillis"`
				}
				if err := json.Unmarshal(response.Result.Data, &state); err != nil {
					t.Fatal(err)
				}
				if (count-1)%2 == 0 {
					if state.SampleAtMillis == nil || *state.SampleAtMillis != "9007199254740993" {
						t.Fatal("lost the original health sample echo")
					}
				} else if state.SampleAtMillis != nil {
					t.Fatal("invented a sample for an absent snapshot")
				}
			}
		}
	}
	if count != reads+6 || s.next != 4 || len(s.polls) != 1 || s.polls["health"] != reads {
		t.Fatalf("unbounded/lost health state: responses=%d ordinary=%d polls=%v", count, s.next, s.polls)
	}
}

func TestOrderedHealthReadRequiresExactLaneAndOriginalContext(t *testing.T) {
	for _, name := range []string{
		"duplicate", "skipped", "zero", "leading-zero", "overflow", "max-not-next", "nonce", "bad-nonce", "unknown-lane",
		"browser-method", "settings-method", "browser-lane", "settings-lane", "status-method", "effect-method", "polling-method",
		"empty", "extra", "missing-instance", "invalid-snapshot", "duplicate-field", "profile", "generation", "no-context", "operation",
	} {
		t.Run(name, func(t *testing.T) {
			s := idleServer(t)
			handshake(s)
			ctx := s.context()
			id := "desktop-poll-health:" + idleNonce + ":"
			if response := s.dispatch(context.Background(), request(id+"1", "computer.connector.health", idleHealthBody, &ctx)); response.Result == nil {
				t.Fatal("first health read refused")
			}
			var invalid wire.Request
			if err := json.Unmarshal(request(id+"2", "computer.connector.health", idleHealthBody, &ctx), &invalid); err != nil {
				t.Fatal(err)
			}
			switch name {
			case "duplicate":
				invalid.Id = id + "1"
			case "skipped":
				invalid.Id = id + "3"
			case "zero":
				invalid.Id = id + "0"
			case "leading-zero":
				invalid.Id = id + "02"
			case "overflow":
				invalid.Id = id + "18446744073709551616"
			case "max-not-next":
				invalid.Id = id + "18446744073709551615"
			case "nonce":
				invalid.Id = "desktop-poll-health:a0000000-0000-4000-8000-000000000002:2"
			case "bad-nonce":
				invalid.Id = "desktop-poll-health:invalid:2"
			case "unknown-lane":
				invalid.Id = "desktop-poll-health-other:" + idleNonce + ":2"
			case "browser-method":
				invalid.Method = "chat.browser.next"
			case "settings-method":
				invalid.Method = "computer.settings.document.next"
			case "browser-lane":
				invalid.Id = "desktop-poll-browser:" + idleNonce + ":1"
			case "settings-lane":
				invalid.Id = "desktop-poll-settings:" + idleNonce + ":1"
			case "status-method":
				invalid.Method = "core.status"
			case "effect-method":
				invalid.Method = "core.retirement.prepare"
				invalid.Params.OperationId = optional("effect")
			case "polling-method":
				invalid.Method = "computer.connector.polling"
			case "empty":
				invalid.Params.Body = json.RawMessage(`{}`)
			case "extra":
				invalid.Params.Body = json.RawMessage(idleHealthBody[:len(idleHealthBody)-1] + `,"extra":true}`)
			case "missing-instance":
				invalid.Params.Body = bytes.ReplaceAll(invalid.Params.Body, []byte(`,"expectedInstanceId":"instance"`), nil)
			case "invalid-snapshot":
				invalid.Params.Body = json.RawMessage(idleHealthBody[:len(idleHealthBody)-1] + `,"snapshot":{}}`)
			case "duplicate-field":
				invalid.Params.Body = json.RawMessage(idleHealthBody[:len(idleHealthBody)-1] + `,"expectedInstanceId":"instance"}`)
			case "profile":
				invalid.Params.Context.ProfileId = "other"
			case "generation":
				invalid.Params.Context.BackendGeneration = "stale"
			case "no-context":
				invalid.Params.Context = nil
			case "operation":
				invalid.Params.OperationId = optional("not-read-only")
			}
			raw, err := json.Marshal(invalid)
			if err != nil {
				t.Fatal(err)
			}
			if response := s.dispatch(context.Background(), raw); response.Error == nil {
				t.Fatalf("invalid health read admitted: %+v", response)
			}
			if response := s.dispatch(context.Background(), request(id+"2", "computer.connector.health", idleHealthBody, &ctx)); response.Result == nil {
				t.Fatal("invalid attempt consumed the original sequence")
			}
		})
	}
}

func TestOrderedHealthReadRequiresHandshakeAndRegisteredHandler(t *testing.T) {
	for _, connected := range []bool{false, true} {
		s := idleServer(t)
		if connected {
			delete(s.config.Methods, "computer.connector.health")
			handshake(s)
		}
		ctx := s.context()
		raw := request("desktop-poll-health:"+idleNonce+":1", "computer.connector.health", idleHealthBody, &ctx)
		if response := s.dispatch(context.Background(), raw); response.Error == nil || len(s.polls) != 0 {
			t.Fatal("health lane admitted without handshake or handler")
		}
	}
}

func TestOrderedHealthReadSequenceCannotWrap(t *testing.T) {
	s := idleServer(t)
	handshake(s)
	ctx := s.context()
	s.polls["health"] = ^uint64(0) - 1
	id := "desktop-poll-health:" + idleNonce + ":"
	if response := s.dispatch(context.Background(), request(id+"18446744073709551615", "computer.connector.health", idleHealthBody, &ctx)); response.Result == nil {
		t.Fatal("last uint64 sequence refused")
	}
	for _, sequence := range []string{"18446744073709551615", "18446744073709551616", "0", "1"} {
		if response := s.dispatch(context.Background(), request(id+sequence, "computer.connector.health", idleHealthBody, &ctx)); response.Error == nil {
			t.Fatalf("wrapped/replayed sequence admitted: %s", sequence)
		}
	}
}

// The end of the pipe is told once to a method that follows it, before its
// handlers are joined; the reply that can no longer be taken is then no failure.
// Without such a method it stays a lost response.
func TestServeTellsTheEndOfThePipe(t *testing.T) {
	for name, follows := range map[string]bool{
		"followed":     true,
		"not followed": false,
	} {
		t.Run(name, func(t *testing.T) {
			gone := make(chan struct{})
			var told atomic.Int32
			out := &sealedWriter{closed: make(chan struct{})}
			method := envelope.Method{
				Concurrent: true,
				Handle: func(context.Context, envelope.Request) (*envelope.Outcome, error) {
					if follows {
						<-gone
					}
					// Serve ends ctx before it closes the pipe, and an answer in
					// between is delivered. Only one held until the pipe is closed
					// is sure to be undeliverable.
					<-out.closed
					return &envelope.Outcome{
						Status: "ok",
						Data:   json.RawMessage(`{}`),
					}, nil
				},
			}
			if follows {
				method.PeerGone = func() { told.Add(1); close(gone) }
			}
			s, err := New(Config{
				BuildID:    "build",
				ProfileID:  "test",
				Generation: "generation",
				Methods:    map[string]envelope.Method{"computer.workspace.read": method},
			})
			if err != nil {
				t.Fatal(err)
			}
			current := s.context()
			var in bytes.Buffer
			for _, data := range [][]byte{request(seq(1), "core.handshake", helloBody, nil), request(seq(2), "computer.workspace.read", `{}`, &current)} {
				if err := ipc.WriteFrame(&in, data); err != nil {
					t.Fatal(err)
				}
			}
			err = s.Serve(context.Background(), io.NopCloser(&in), out)
			if follows && (err != nil || told.Load() != 1) {
				t.Fatal(err, told.Load())
			}
			if !follows && !errors.Is(err, io.ErrClosedPipe) {
				t.Fatal("lost response marked success", err)
			}
		})
	}
}

// sealedWriter refuses writes once it was closed, as a pipe does.
type sealedWriter struct {
	closed chan struct{}
}

func (w *sealedWriter) Write(data []byte) (int, error) {
	select {
	case <-w.closed:
		return 0, io.ErrClosedPipe
	default:
		return len(data), nil
	}
}
func (w *sealedWriter) Close() error { close(w.closed); return nil }

func TestNewRefusesAGuardedMethodWithoutHandler(t *testing.T) {
	served := func(context.Context, envelope.Request) (*envelope.Outcome, error) {
		return &envelope.Outcome{Status: "ok"}, nil
	}
	guarded := envelope.Guard(map[string]envelope.Method{
		"core.none": {},
		"core.some": {Handle: served},
	}, func() bool { return true }, func() *envelope.Outcome { return nil })
	register := func(m envelope.Method) error {
		_, err := New(Config{
			BuildID:    "build",
			ProfileID:  "test",
			Generation: "generation",
			Methods:    map[string]envelope.Method{"chat.retired.list": m},
		})
		return err
	}
	if err := register(guarded["core.some"]); err != nil {
		t.Fatalf("control registration failed: %v", err)
	}
	if err := register(guarded["core.none"]); err == nil {
		t.Fatal("server accepted a guarded method with no handler")
	}
}

// A peer that cannot know the profile yet is answered the identity of the one
// the backend opened, and speaks of that one from then on.
func TestHandshakeAdmitsAnUnstatedProfile(t *testing.T) {
	s := server(t)
	body := strings.Replace(helloBody, `"test"`, `"`+Unstated+`"`, 1)
	r := s.dispatch(context.Background(), request(seq(1), "core.handshake", body, nil))
	if r.Result == nil || r.Result.Context.ProfileId != "test" || !strings.Contains(string(r.Result.Data), `"profileId":"test"`) {
		t.Fatalf("%+v", r)
	}
}

// A version 2 profile is said to take mutations, another says nothing.
func TestHandshakeSaysWhetherTheProfileTakesMutations(t *testing.T) {
	for _, mutations := range []bool{false, true} {
		s := server(t)
		s.config.ProfileMutations = mutations
		r := s.dispatch(context.Background(), request(seq(1), "core.handshake", helloBody, nil))
		if r.Result == nil || strings.Contains(string(r.Result.Data), `"profileMutations":true`) != mutations {
			t.Fatalf("%v %+v", mutations, r)
		}
	}
}

// The refusal of a profile answers a handshake with its code, and any other
// first frame as a served connection does.
func TestRefuseAnswersTheFirstFrameAsAServerDoes(t *testing.T) {
	refused := func(first []byte) string {
		var in, out bytes.Buffer
		ipc.WriteFrame(&in, first)
		ipc.WriteFrame(&in, request(seq(2), "core.status", `{}`, nil))
		if err := Refuse(&in, &out, "build", "PROFILE_PATH_REFUSED"); err != nil {
			t.Fatal(err)
		}
		reply, err := ipc.ReadFrame(&out)
		if err != nil || out.Len() != 0 || in.Len() == 0 {
			t.Fatal(err)
		}
		return string(reply)
	}
	hello := request(seq(1), "core.handshake", helloBody, nil)
	if got := refused(hello); got != `{"jsonrpc":"2.0","id":"`+seq(1)+`","error":{"code":-32001,"message":"PROFILE_PATH_REFUSED"}}` {
		t.Fatal(got)
	}
	for name, first := range map[string][]byte{
		"not JSON":         []byte("{"),
		"an empty object":  []byte(`{}`),
		"a doubled member": bytes.Replace(hello, []byte(`"jsonrpc":"2.0",`), []byte(`"jsonrpc":"2.0","jsonrpc":"2.0",`), 1),
		"an unordered ID":  request("one", "core.handshake", helloBody, nil),
		"a gap":            request(seq(5), "core.handshake", helloBody, nil),
		"no handshake":     request(seq(1), "core.status", `{}`, nil),
		"an empty hello":   request(seq(1), "core.handshake", `{}`, nil),
		"another build":    request(seq(1), "core.handshake", strings.Replace(helloBody, `"build"`, `"other"`, 1), nil),
	} {
		if got, want := refused(first), server(t).dispatch(context.Background(), first); want.Error == nil || strings.Contains(got, "PROFILE_PATH_REFUSED") || !strings.Contains(got, want.Error.Message) {
			t.Error(name, got, want.Error)
		}
	}
	var out bytes.Buffer
	if err := Refuse(&bytes.Buffer{}, &out, "build", "PROFILE_PATH_REFUSED"); err == nil || out.Len() != 0 {
		t.Fatal("answered a peer that sent nothing")
	}
}
