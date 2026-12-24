package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/ipc"
)

// Request belongs to this adapter. Module adapters map it to independent contracts.
type Request struct {
	RequestID   string
	OperationID string
	Body        json.RawMessage
	// Ending is closed when the owner stops the connector this call came over.
	// Only a Settles method is given one.
	Ending <-chan struct{}
}
type Outcome struct {
	NativeRefusalReason string
	// RefusalReason is a closed explanation of a refused Code, never a
	// replacement for it: callers keep the code and its never-retry semantics.
	RefusalReason string
	Status        string
	Code          string
	Data          json.RawMessage
}

// WithRefusalReason attaches a closed explanation, derived from the outcome's
// own code, to a refused outcome only. Any other status, a nil outcome and an
// empty explanation are returned unchanged.
func (o *Outcome) WithRefusalReason(explain func(code string) string) *Outcome {
	if o != nil && o.Status == "refused" && explain != nil {
		if reason := explain(o.Code); reason != "" {
			o.RefusalReason = reason
		}
	}
	return o
}

type Method struct {
	// Trusted boot opts in only for handlers that await a reciprocal desktop
	// capability. All existing owners remain serialized by default, and those
	// that wire.AnsweredInOrder names always: New refuses them otherwise, also
	// as Shared.
	Concurrent bool
	// Shared is a read that runs beside the other Shared calls of its
	// connection, up to sharedCalls of them; one past that waits for a place,
	// in the order sent. A call that runs alone, or carries an operation ID,
	// starts after the Shared calls sent before it have ended.
	Shared bool
	// Ahead is a waiting read that no call of its connection holds back: it is
	// served as soon as it arrives, before calls sent earlier that still wait
	// for their turn. In all else it is a Concurrent call. A connection that
	// has one is read beside its calls, so closing it must end a read under
	// way, as it does for a socket.
	Ahead bool
	// Settles is a call that may wait long for another program. Once
	// Request.Ending is closed it ends that wait by itself, and a change among
	// them, which carries an operation ID, then answers what is known of it.
	Settles bool
	Handle  func(context.Context, Request) (*Outcome, error)
	// AfterReply is a trusted, nonblocking local delivery notification. True
	// means an OK frame was completely written, not received/acknowledged by
	// the peer or retained durably. It is never called for an uninvoked handler.
	AfterReply func(Request, bool)
	// PeerGone is called once when Serve stops reading the pipe: no request can
	// arrive and no answer the handlers wait for can come. It must not block.
	// Where a method has one, a reply that the closed pipe can no longer take
	// is dropped and is not Serve's failure.
	PeerGone func()
}
type Config struct {
	BuildID    string
	ProfileID  string
	Generation string
	Methods    map[string]Method
}
type Server struct {
	config    Config
	started   time.Time
	connected bool
	// One connection nonce and constant-size sequence state replace a request
	// history: the ordinary lane retains its last admitted sequence and each
	// fixed read lane its own. Memory is bounded by in-flight work only.
	nonce string
	next  uint64
	polls map[string]uint64
}

var orderedRequest = regexp.MustCompile(`^desktop-call:([a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}):([1-9][0-9]{0,19})$`)

func New(config Config) (*Server, error) {
	identity := wire.Identity{ProtocolMajor: wire.ProtocolMajor, ProtocolMinor: wire.ProtocolMinor, BuildId: config.BuildID, ProfileId: config.ProfileID, BackendGeneration: config.Generation, Capabilities: []string{"core.status"}, MaxFrameBytes: ipc.MaxFrameBytes}
	if err := validate("Identity", identity); err != nil {
		return nil, err
	}
	methods := make(map[string]Method, len(config.Methods))
	for name, method := range config.Methods {
		if !wire.KnownMethod(name) || name == "core.handshake" || name == "core.status" || method.Handle == nil {
			return nil, errors.New("invalid method registration")
		}
		// The desktop takes an answer to core.status for the proof that these
		// were answered before it, which holds only on the reader's own path.
		if (method.Concurrent || method.Shared || method.Ahead) && wire.AnsweredInOrder(name) {
			return nil, fmt.Errorf("%s is answered in order and cannot run beside others", name)
		}
		methods[name] = method
	}
	config.Methods = methods
	return &Server{config: config, started: time.Now(), polls: make(map[string]uint64)}, nil
}

// sharedCalls bounds the Shared calls one connection runs at once, as many as
// a reciprocal exchange keeps under way. What a call holds is bounded for the
// engine by its owner, as the filesystem bounds its searches.
const sharedCalls = 8

// readAhead bounds the calls that wait for their turn on a connection with an
// Ahead method, which is found behind them. Its client leaves no more than this
// many unanswered (apps/desktop/bridge/connector.ts).
const readAhead = 32

// arrival is one request as it was admitted, or why no more is read.
type arrival struct {
	response wire.Response
	call     *invocation
	err      error
}

// Serve owns the supplied pipe endpoints for its lifetime. Cancellation closes
// those exact endpoints to interrupt blocked IO and propagates to the handler;
// it does not establish cancellation of module-owned OS/provider work.
func (s *Server) Serve(parent context.Context, in io.ReadCloser, out io.WriteCloser) (result error) {
	ctx, cancel := context.WithCancel(parent)
	var closed sync.Once
	closePipes := func() { closed.Do(func() { _ = in.Close(); _ = out.Close() }) }
	var workers sync.WaitGroup
	var output sync.Mutex
	var outputErr error
	// left: the peer closed its pipe, and an owner was told of it.
	var left atomic.Bool
	// Bound outstanding reciprocal calls without blocking the reader that must
	// accept their completion. Saturation refuses before invoking any owner.
	pending := make(chan struct{}, 32)
	places := make(chan struct{}, sharedCalls)
	var shared sync.WaitGroup
	stop := make(chan struct{})
	terminal := make(chan struct{})
	go func() {
		defer close(terminal)
		select {
		case <-ctx.Done():
			closePipes()
		case <-stop:
		}
	}()
	defer func() {
		for _, method := range s.config.Methods {
			if method.PeerGone != nil {
				method.PeerGone()
			}
		}
		cancel()
		closePipes()
		workers.Wait()
		close(stop)
		<-terminal
		result = errors.Join(result, outputErr)
	}()
	write := func(response wire.Response) error {
		output.Lock()
		defer output.Unlock()
		if outputErr != nil {
			return outputErr
		}
		if left.Load() {
			return errPeerLeft
		}
		response = boundResponse(response)
		encoded, err := responseJSON(response)
		if err != nil && response.Result != nil {
			response.Result.Status = "unknown"
			response.Result.Code = optional("owner_output_invalid")
			response.Result.Data = nil
			encoded, err = responseJSON(response)
		}
		if err == nil {
			err = ipc.WriteFrame(out, encoded)
		}
		// The write that the peer's end interrupted.
		if err != nil && left.Load() {
			return errPeerLeft
		}
		if err != nil {
			outputErr = fmt.Errorf("response delivery unknown: %w", err)
			cancel()
		}
		return outputErr
	}
	invokeAndWrite := func(call *invocation) error {
		response := s.invoke(ctx, call)
		err := write(response)
		if call.method.AfterReply != nil {
			operation := ""
			if call.request.Params.OperationId != nil {
				operation = *call.request.Params.OperationId
			}
			call.method.AfterReply(Request{RequestID: call.request.Id, OperationID: operation, Body: call.request.Params.Body}, err == nil && response.Result != nil && response.Result.Status == "ok")
		}
		return err
	}
	// beside serves a call beside every other one, or refuses it.
	beside := func(call *invocation) error {
		select {
		case pending <- struct{}{}:
			workers.Add(1)
			go func() {
				defer workers.Done()
				defer func() { <-pending }()
				_ = invokeAndWrite(call)
			}()
			return nil
		default:
			return write(s.result(call.request, &Outcome{Status: "unavailable", Code: "handler_backpressure"}))
		}
	}
	receive := func() arrival {
		data, err := ipc.ReadFrame(in)
		if err != nil {
			return arrival{err: err}
		}
		response, call := s.prepareDispatch(data)
		return arrival{response: response, call: call}
	}
	if s.servesAhead() {
		// Such a connection is read beside its calls: one that waits for its
		// turn, or runs alone, keeps nothing behind it from the reader.
		read, arrivals := receive, make(chan arrival, readAhead)
		workers.Add(1)
		go func() {
			defer workers.Done()
			for {
				next := read()
				if next.call != nil && next.call.method.Ahead {
					// A reply that cannot be written ends ctx.
					_ = beside(next.call)
					continue
				}
				select {
				case arrivals <- next:
				case <-ctx.Done():
					return
				}
				if next.err != nil {
					return
				}
			}
		}()
		receive = func() arrival {
			select {
			case next := <-arrivals:
				return next
			case <-ctx.Done():
				return arrival{err: ctx.Err()}
			}
		}
	}
	invalid := 0
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		next := receive()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		response, call, err := next.response, next.call, next.err
		if err == io.EOF {
			left.Store(s.followsPeer())
			return nil
		}
		if err != nil {
			return fmt.Errorf("protocol frame: %w", err)
		}
		// A peer that keeps sending requests refused before any owner runs
		// (malformed frames, refused sequences, stale contexts, unknown
		// methods) is cut off after wire.MaxConsecutiveInvalidRequests. A
		// conforming peer sends none. Any admitted request, including a
		// capacity refusal, resets the count: a valid stream has no limit. A
		// call that is served ahead of the others passes by here and does not.
		if call == nil && response.Error != nil {
			invalid++
		} else {
			invalid = 0
		}
		if call != nil && call.method.Shared {
			// Nothing more is started while every place is taken, so what follows
			// keeps its order.
			select {
			case places <- struct{}{}:
			case <-ctx.Done():
				return ctx.Err()
			}
			shared.Add(1)
			workers.Add(1)
			go func() {
				defer workers.Done()
				defer shared.Done()
				defer func() { <-places }()
				_ = invokeAndWrite(call)
			}()
			continue
		}
		if call != nil && (!call.method.Concurrent || call.request.Params.OperationId != nil) {
			shared.Wait()
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		if call != nil {
			serve := invokeAndWrite
			if call.method.Concurrent {
				serve = beside
			}
			if err := serve(call); err != nil {
				return err
			}
			continue
		}
		if err := write(response); err != nil {
			return err
		}
		if invalid >= wire.MaxConsecutiveInvalidRequests {
			return errors.New("consecutive invalid request bound exhausted")
		}
	}
}

// errPeerLeft marks a reply that was not delivered to a peer that had left.
var errPeerLeft = errors.New("response not delivered: the peer left")

func (s *Server) followsPeer() bool {
	for _, method := range s.config.Methods {
		if method.PeerGone != nil {
			return true
		}
	}
	return false
}

func (s *Server) servesAhead() bool {
	for _, method := range s.config.Methods {
		if method.Ahead {
			return true
		}
	}
	return false
}

type invocation struct {
	request wire.Request
	method  Method
}

func (s *Server) dispatch(ctx context.Context, data []byte) wire.Response {
	response, call := s.prepareDispatch(data)
	if call != nil {
		return s.invoke(ctx, call)
	}
	return response
}

// Called only by the pipe reader. Handshake, request sequencing and all
// boundary validation finish before a handler may run concurrently.
func (s *Server) prepareDispatch(data []byte) (wire.Response, *invocation) {
	if err := ipc.ValidateJSON(data); err != nil {
		return fault("", -32700, "invalid JSON"), nil
	}
	if err := wire.Validate("Request", data); err != nil {
		return fault("", -32600, "invalid request"), nil
	}
	var req wire.Request
	if err := json.Unmarshal(data, &req); err != nil {
		return fault("", -32600, "invalid request"), nil
	}
	if strings.HasPrefix(req.Id, "desktop-poll-") {
		if !s.admitPoll(req) {
			return fault(req.Id, -32600, "invalid ordered poll"), nil
		}
	} else if !orderedRequest.MatchString(req.Id) {
		return fault(req.Id, -32600, "unsequenced request ID"), nil
	} else if !s.admitSequence(req.Id) {
		return fault(req.Id, -32600, "invalid request sequence"), nil
	}
	if req.Method == "core.handshake" {
		return s.handshake(req), nil
	}
	if !s.connected {
		return fault(req.Id, -32001, "handshake required"), nil
	}
	expected := s.context()
	if req.Params.Context == nil || *req.Params.Context != expected {
		return fault(req.Id, -32002, "stale backend context"), nil
	}
	if !wire.KnownMethod(req.Method) {
		return fault(req.Id, -32601, "unknown method"), nil
	}
	if wire.RequiresOperationID(req.Method) != (req.Params.OperationId != nil) {
		return fault(req.Id, -32602, "invalid operation identity"), nil
	}
	if req.Method == "core.status" {
		if req.Params.OperationId != nil || wire.Validate("Empty", req.Params.Body) != nil {
			return fault(req.Id, -32602, "invalid status parameters"), nil
		}
		data, _ := json.Marshal(wire.Status{Pid: strconv.Itoa(os.Getpid()), StartedAt: s.started.UTC().Format(time.RFC3339Nano), UptimeNanoseconds: strconv.FormatInt(time.Since(s.started).Nanoseconds(), 10), BuildId: s.config.BuildID, ProfileId: s.config.ProfileID, BackendGeneration: s.config.Generation})
		return s.result(req, &Outcome{Status: "ok", Data: data}), nil
	}
	method, exists := s.config.Methods[req.Method]
	if !exists {
		return s.result(req, &Outcome{Status: "unavailable", Code: "capability_unavailable"}), nil
	}
	return wire.Response{}, &invocation{request: req, method: method}
}

// The exact next ordinary sequence under the connection nonce consumes its ID
// before any later validation, as one request ID did in a request history:
// a refused request cannot be resent, and the next one stays admissible.
// Replays, gaps, a foreign nonce and an exhausted uint64 are refused.
func (s *Server) admitSequence(id string) bool {
	parts := orderedRequest.FindStringSubmatch(id)
	if len(parts) != 3 || (s.nonce != "" && s.nonce != parts[1]) {
		return false
	}
	sequence, err := strconv.ParseUint(parts[2], 10, 64)
	if err != nil || s.next == ^uint64(0) || sequence != s.next+1 {
		return false
	}
	s.nonce, s.next = parts[1], sequence
	return true
}

var orderedPoll = regexp.MustCompile(`^desktop-poll-(browser|settings|health):([a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}):([1-9][0-9]{0,19})$`)

// This private namespace admits only registered ordered reads under the
// connection nonce adopted by the ordinary lane. It cannot admit an effect,
// renew authority or reset a request fence. A refused poll does not advance
// its lane. The pipe reader alone owns these constant-space counters.
func (s *Server) admitPoll(req wire.Request) bool {
	parts := orderedPoll.FindStringSubmatch(req.Id)
	if len(parts) != 4 || !s.connected || req.Params.Context == nil || *req.Params.Context != s.context() || req.Params.OperationId != nil {
		return false
	}
	method, shape := "chat.browser.next", "BrowserNext"
	switch parts[1] {
	case "settings":
		method, shape = "computer.settings.document.next", "SettingsDocumentNext"
	case "health":
		method, shape = "computer.connector.health", "ComputerConnectorHealthRequest"
	}
	if req.Method != method || s.config.Methods[method].Handle == nil || wire.Validate(shape, req.Params.Body) != nil || s.nonce != parts[2] {
		return false
	}
	sequence, err := strconv.ParseUint(parts[3], 10, 64)
	previous := s.polls[parts[1]]
	if err != nil || previous == ^uint64(0) || sequence != previous+1 {
		return false
	}
	s.polls[parts[1]] = sequence
	return true
}

func (s *Server) invoke(ctx context.Context, call *invocation) wire.Response {
	req := call.request

	operationID := ""
	if req.Params.OperationId != nil {
		operationID = *req.Params.OperationId
	}
	outcome, err := call.method.Handle(ctx, Request{RequestID: req.Id, OperationID: operationID, Body: req.Params.Body})
	// Only the owner can establish the effect result. A handler failure is unknown.
	if err != nil || outcome == nil {
		return s.result(req, &Outcome{Status: "unknown", Code: "owner_outcome_unknown"})
	}
	return s.result(req, outcome)
}

func (s *Server) handshake(req wire.Request) wire.Response {
	if s.connected || req.Params.Context != nil || req.Params.OperationId != nil {
		return fault(req.Id, -32001, "invalid handshake lifecycle")
	}
	if err := wire.Validate("Handshake", req.Params.Body); err != nil {
		return fault(req.Id, -32602, "invalid handshake")
	}
	var hello wire.Handshake
	if err := json.Unmarshal(req.Params.Body, &hello); err != nil {
		return fault(req.Id, -32602, "invalid handshake")
	}
	if hello.ProtocolMajor != wire.ProtocolMajor || hello.ProtocolMinor > wire.ProtocolMinor || hello.BuildId != s.config.BuildID || hello.ProfileId != s.config.ProfileID {
		return fault(req.Id, -32003, "incompatible backend identity")
	}
	caps := []string{"core.status"}
	// Stable capability order is part of deterministic handshake generation.
	for _, name := range wire.MethodNames() {
		if _, ok := s.config.Methods[name]; ok {
			caps = append(caps, name)
		}
	}
	identity := wire.Identity{ProtocolMajor: wire.ProtocolMajor, ProtocolMinor: wire.ProtocolMinor, BuildId: s.config.BuildID, ProfileId: s.config.ProfileID, BackendGeneration: s.config.Generation, Capabilities: caps, MaxFrameBytes: ipc.MaxFrameBytes}
	data, _ := json.Marshal(identity)
	s.connected = true
	return s.result(req, &Outcome{Status: "ok", Data: data})
}
func (s *Server) context() wire.Context {
	return wire.Context{ProfileId: s.config.ProfileID, BackendGeneration: s.config.Generation}
}
func (s *Server) result(req wire.Request, outcome *Outcome) wire.Response {
	return wire.Response{Jsonrpc: "2.0", Id: &req.Id, Result: &wire.Outcome{Status: outcome.Status, RequestId: req.Id, Context: s.context(), OperationId: req.Params.OperationId, Data: outcome.Data, Code: optional(outcome.Code), NativeRefusalReason: optional(outcome.NativeRefusalReason), RefusalReason: optional(outcome.RefusalReason)}}
}
func fault(id string, code int32, message string) wire.Response {
	return wire.Response{Jsonrpc: "2.0", Id: optional(id), Error: &wire.Fault{Code: code, Message: message}}
}
func optional(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}
func validate(name string, value interface{}) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return wire.Validate(name, data)
}

// Bound owner output before serialization/validation. Raw JSON expansion is
// conservatively counted without building a second, potentially huge response.
func boundResponse(response wire.Response) wire.Response {
	result := response.Result
	if result == nil {
		return response
	}
	unknown := func() wire.Response {
		result.Status = "unknown"
		result.Data = nil
		result.Code = optional("owner_output_bound")
		return response
	}
	if len(result.Status) > 256 || (result.Code != nil && len(*result.Code) > 256) || len(result.Data) > ipc.MaxFrameBytes {
		return unknown()
	}
	if len(result.Data) == 0 {
		return response
	}
	header := response
	metadata := *result
	metadata.Data = nil
	header.Result = &metadata
	encoded, err := json.Marshal(header)
	if err != nil {
		return unknown()
	}
	bound := len(encoded) + 8 + len(result.Data)
	for _, character := range []byte{'<', '>', '&'} {
		bound += 5 * bytes.Count(result.Data, []byte{character})
	}
	bound += 3 * (bytes.Count(result.Data, []byte{0xe2, 0x80, 0xa8}) + bytes.Count(result.Data, []byte{0xe2, 0x80, 0xa9}))
	if bound > ipc.MaxFrameBytes {
		return unknown()
	}
	return response
}

func responseJSON(response wire.Response) ([]byte, error) {
	encoded, err := json.Marshal(response)
	if err != nil {
		return nil, err
	}
	if err := ipc.ValidateJSON(encoded); err != nil {
		return nil, err
	}
	if err := wire.Validate("Response", encoded); err != nil {
		return nil, err
	}
	return encoded, nil
}
