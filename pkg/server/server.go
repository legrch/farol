// Package server serves the methods of one connection over framed streams: it
// admits each request in its order, bounds what runs beside it and answers once.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
)

// Unstated is the profile ID of a hello from a peer that cannot know it yet:
// the backend opened the profile of a state directory itself, and the identity
// it answers names it.
const Unstated = "unstated"

type Config struct {
	BuildID    string
	ProfileID  string
	Generation string
	Methods    map[string]envelope.Method
	// ProfileMutations says in the handshake that the served profile takes
	// mutations.
	ProfileMutations bool
	SavedSettings    bool
}
type Server struct {
	config    Config
	started   time.Time
	connected bool
	// One connection nonce and constant-size sequence state replace a request
	// history: the ordinary lane retains its last admitted sequence and each
	// lane of a method its own. Memory is bounded by in-flight work only.
	nonce string
	next  uint64
	polls map[string]uint64
}

var orderedRequest = regexp.MustCompile(`^desktop-call:([a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}):([1-9][0-9]{0,19})$`)

func New(config Config) (*Server, error) {
	identity := wire.Identity{
		ProtocolMajor:     wire.ProtocolMajor,
		ProtocolMinor:     wire.ProtocolMinor,
		BuildId:           config.BuildID,
		ProfileId:         config.ProfileID,
		BackendGeneration: config.Generation,
		Capabilities:      []string{"core.status"},
		MaxFrameBytes:     ipc.MaxFrameBytes,
	}
	if err := validate("Identity", identity); err != nil {
		return nil, err
	}
	methods := make(map[string]envelope.Method, len(config.Methods))
	lanes := make(map[string]bool)
	for name, method := range config.Methods {
		if !wire.KnownMethod(name) || name == "core.handshake" || name == "core.status" || method.Handle == nil {
			return nil, errors.New("invalid method registration")
		}
		// The desktop takes an answer to core.status for the proof that these
		// were answered before it, which holds only on the reader's own path.
		if (method.Concurrent || method.Shared || method.Ahead) && wire.AnsweredInOrder(name) {
			return nil, fmt.Errorf("%s is answered in order and cannot run beside others", name)
		}
		if lane := method.Lane; lane != (envelope.Lane{}) {
			// A lane admits reads alone, each lane those of one method.
			if !laneName.MatchString(lane.Name) || lane.Body == "" || lanes[lane.Name] || wire.RequiresOperationID(name) {
				return nil, fmt.Errorf("%s has no lane of its own", name)
			}
			lanes[lane.Name] = true
		}
		methods[name] = method
	}
	config.Methods = methods
	return &Server{
		config:  config,
		started: time.Now(),
		polls:   make(map[string]uint64),
	}, nil
}

// Refuse answers a peer's handshake with why this backend of buildID cannot
// serve. The first frame passes the checks of a served connection, and one that
// fails them is answered as there. It serves nothing and reads nothing further.
func Refuse(in io.Reader, out io.Writer, buildID, code string) error {
	data, err := ipc.ReadFrame(in)
	if err != nil {
		return err
	}
	s := &Server{config: Config{BuildID: buildID}}
	req, refused := s.admit(data)
	if refused == nil && req.Method != "core.handshake" {
		refused = faulted(req.Id, -32001, "handshake required")
	}
	if refused == nil {
		var hello wire.Handshake
		if hello, refused = s.hello(req); refused == nil && !s.speaks(hello) {
			refused = faulted(req.Id, -32003, "incompatible backend identity")
		}
	}
	if refused == nil {
		refused = faulted(req.Id, -32001, code)
	}
	encoded, err := responseJSON(*refused)
	if err != nil {
		return err
	}
	return ipc.WriteFrame(out, encoded)
}

type invocation struct {
	request wire.Request
	method  envelope.Method
}

// admit reads one frame as the next request of this connection, or answers why
// it is none.
func (s *Server) admit(data []byte) (wire.Request, *wire.Response) {
	var req wire.Request
	if err := ipc.ValidateJSON(data); err != nil {
		return req, faulted("", -32700, "invalid JSON")
	}
	if err := wire.Validate("Request", data); err != nil {
		return req, faulted("", -32600, "invalid request")
	}
	if err := json.Unmarshal(data, &req); err != nil {
		return req, faulted("", -32600, "invalid request")
	}
	if strings.HasPrefix(req.Id, "desktop-poll-") {
		if !s.admitPoll(req) {
			return req, faulted(req.Id, -32600, "invalid ordered poll")
		}
	} else if !orderedRequest.MatchString(req.Id) {
		return req, faulted(req.Id, -32600, "unsequenced request ID")
	} else if !s.admitSequence(req.Id) {
		return req, faulted(req.Id, -32600, "invalid request sequence")
	}
	return req, nil
}

// Called only by the pipe reader. Handshake, request sequencing and all
// boundary validation finish before a handler may run concurrently.
func (s *Server) prepareDispatch(data []byte) (wire.Response, *invocation) {
	req, refused := s.admit(data)
	if refused != nil {
		return *refused, nil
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
		data, _ := json.Marshal(wire.Status{
			Pid:               strconv.Itoa(os.Getpid()),
			StartedAt:         s.started.UTC().Format(time.RFC3339Nano),
			UptimeNanoseconds: strconv.FormatInt(time.Since(s.started).Nanoseconds(), 10),
			BuildId:           s.config.BuildID,
			ProfileId:         s.config.ProfileID,
			BackendGeneration: s.config.Generation,
		})
		return s.result(req, &envelope.Outcome{
			Status: "ok",
			Data:   data,
		}), nil
	}
	method, exists := s.config.Methods[req.Method]
	if !exists {
		return s.result(req, &envelope.Outcome{
			Status: "unavailable",
			Code:   "capability_unavailable",
		}), nil
	}
	return wire.Response{}, &invocation{
		request: req,
		method:  method,
	}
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

var laneName = regexp.MustCompile(`^[a-z]+$`)
var orderedPoll = regexp.MustCompile(`^desktop-poll-([a-z]+):([a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}):([1-9][0-9]{0,19})$`)

// This private namespace admits only registered ordered reads under the
// connection nonce adopted by the ordinary lane. It cannot admit an effect,
// renew authority or reset a request fence. A refused poll does not advance
// its lane. The pipe reader alone owns these constant-space counters.
func (s *Server) admitPoll(req wire.Request) bool {
	parts := orderedPoll.FindStringSubmatch(req.Id)
	if len(parts) != 4 || !s.connected || req.Params.Context == nil || *req.Params.Context != s.context() || req.Params.OperationId != nil {
		return false
	}
	method := s.config.Methods[req.Method]
	if method.Handle == nil || method.Lane.Name != parts[1] || wire.Validate(method.Lane.Body, req.Params.Body) != nil || s.nonce != parts[2] {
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
	outcome, err := call.method.Handle(ctx, envelope.Request{
		RequestID:   req.Id,
		OperationID: operationID,
		Body:        req.Params.Body,
	})
	// Only the owner can establish the effect result. A handler failure is unknown.
	if err != nil || outcome == nil {
		return s.result(req, &envelope.Outcome{
			Status: "unknown",
			Code:   "owner_outcome_unknown",
		})
	}
	return s.result(req, outcome)
}

// hello reads the body of a first handshake.
func (s *Server) hello(req wire.Request) (wire.Handshake, *wire.Response) {
	var hello wire.Handshake
	if s.connected || req.Params.Context != nil || req.Params.OperationId != nil {
		return hello, faulted(req.Id, -32001, "invalid handshake lifecycle")
	}
	if err := wire.Validate("Handshake", req.Params.Body); err != nil {
		return hello, faulted(req.Id, -32602, "invalid handshake")
	}
	if err := json.Unmarshal(req.Params.Body, &hello); err != nil {
		return hello, faulted(req.Id, -32602, "invalid handshake")
	}
	return hello, nil
}

// speaks says whether the peer is of this backend's protocol and build.
func (s *Server) speaks(hello wire.Handshake) bool {
	return hello.ProtocolMajor == wire.ProtocolMajor && hello.ProtocolMinor <= wire.ProtocolMinor && hello.BuildId == s.config.BuildID
}

func (s *Server) handshake(req wire.Request) wire.Response {
	hello, refused := s.hello(req)
	if refused != nil {
		return *refused
	}
	if !s.speaks(hello) || hello.ProfileId != s.config.ProfileID && hello.ProfileId != Unstated {
		return fault(req.Id, -32003, "incompatible backend identity")
	}
	caps := []string{"core.status"}
	// Stable capability order is part of deterministic handshake generation.
	for _, name := range wire.MethodNames() {
		if _, ok := s.config.Methods[name]; ok {
			caps = append(caps, name)
		}
	}
	identity := wire.Identity{
		ProtocolMajor:     wire.ProtocolMajor,
		ProtocolMinor:     wire.ProtocolMinor,
		BuildId:           s.config.BuildID,
		ProfileId:         s.config.ProfileID,
		BackendGeneration: s.config.Generation,
		Capabilities:      caps,
		MaxFrameBytes:     ipc.MaxFrameBytes,
	}
	if s.config.SavedSettings {
		identity.SavedSettings = &s.config.SavedSettings
	}
	if s.config.ProfileMutations {
		identity.ProfileMutations = &s.config.ProfileMutations
	}
	data, _ := json.Marshal(identity)
	s.connected = true
	return s.result(req, &envelope.Outcome{
		Status: "ok",
		Data:   data,
	})
}
func (s *Server) context() wire.Context {
	return wire.Context{
		ProfileId:         s.config.ProfileID,
		BackendGeneration: s.config.Generation,
	}
}
func (s *Server) result(req wire.Request, outcome *envelope.Outcome) wire.Response {
	return wire.Response{
		Jsonrpc: "2.0",
		Id:      &req.Id,
		Result: &wire.Outcome{
			Status:              outcome.Status,
			RequestId:           req.Id,
			Context:             s.context(),
			OperationId:         req.Params.OperationId,
			Data:                outcome.Data,
			Code:                optional(outcome.Code),
			NativeRefusalReason: optional(outcome.NativeRefusalReason),
			RefusalReason:       optional(outcome.RefusalReason),
		},
	}
}
func fault(id string, code int32, message string) wire.Response {
	return wire.Response{
		Jsonrpc: "2.0",
		Id:      optional(id),
		Error: &wire.Fault{
			Code:    code,
			Message: message,
		},
	}
}
func faulted(id string, code int32, message string) *wire.Response {
	response := fault(id, code, message)
	return &response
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
