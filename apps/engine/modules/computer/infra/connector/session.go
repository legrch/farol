package connector

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/ipc"
)

// unanswered bounds the requests one connection has without an answer, as many
// as the server reads ahead of a call that waits for its turn.
const unanswered = 32

const (
	methodJoin    = "computer.member.join"
	methodObserve = "computer.member.observe"
	methodLeave   = "computer.member.leave"
)

// session is one connection after its handshake. One goroutine reads it; each
// caller writes its own request in its turn.
type session struct {
	conn         net.Conn
	binding      wire.ComputerConnectorBinding
	nonce        string
	capabilities []string

	// turn holds one value while somebody writes, and guards sequence. The
	// server admits the next sequence only, so numbering and writing are one.
	turn     chan struct{}
	sequence uint64

	mu sync.Mutex
	// pending are the requests without an answer, also those whose caller
	// gave up: a late answer of one is dropped by its entry.
	pending map[string]*pending
	// changed is closed and replaced when an entry of pending goes.
	changed chan struct{}
	// ended is why the connection is over, nil while it serves.
	ended error
	// leaving refuses every new call; left says that the leave was sent.
	leaving, left bool
	// unresolved says that an effect of this connection has no known outcome.
	unresolved bool

	done chan struct{} // closed when the connection has ended
	read chan struct{} // closed when the reader has returned
}

type pending struct {
	method      string
	operationID string
	// reply takes exactly one value, so its sender never waits.
	reply chan reply
}

type reply struct {
	answer client.MemberAnswer
	err    error
}

func (s *session) Capabilities() []string { return slices.Clone(s.capabilities) }

func (s *session) Done() <-chan struct{} { return s.done }

func (s *session) Close() error {
	s.end(failure.New(failure.Unknown, codeClosed))
	<-s.read
	return nil
}

func (s *session) Join(ctx context.Context, digest string) error {
	body, err := json.Marshal(wire.ComputerMemberJoin{Digest: digest})
	if err != nil || wire.Validate("ComputerMemberJoin", body) != nil {
		return failure.New(failure.Refused, codeRequest)
	}
	_, err = s.accepted(ctx, methodJoin, body)
	return err
}

func (s *session) Observe(ctx context.Context) (bool, error) {
	data, err := s.accepted(ctx, methodObserve, []byte("{}"))
	if err != nil {
		return false, err
	}
	var state wire.ComputerMemberState
	if wire.Validate("ComputerMemberState", data) != nil || json.Unmarshal(data, &state) != nil {
		return false, failure.New(failure.Unknown, codeAnswer)
	}
	return state.Stopping, nil
}

func (s *session) Call(ctx context.Context, call client.MemberCall) (client.MemberAnswer, error) {
	// The membership has its own methods, and core those of the connection.
	if strings.HasPrefix(call.Method, "computer.member.") || strings.HasPrefix(call.Method, "core.") ||
		!wire.KnownMethod(call.Method) || wire.RequiresOperationID(call.Method) != (call.OperationID != "") ||
		ipc.ValidateJSON(call.Body) != nil {
		return client.MemberAnswer{}, failure.New(failure.Refused, codeRequest)
	}
	return s.exchange(ctx, call.Method, call.OperationID, call.Body)
}

// Leave sends the departure once nothing sent before it is unanswered, so that
// the server never finds a call of this member under way and refuses it. A
// waiting read is not such a call.
func (s *session) Leave(ctx context.Context, effectsUnresolved bool) (bool, error) {
	s.mu.Lock()
	if s.leaving {
		s.mu.Unlock()
		return effectsUnresolved, failure.New(failure.Refused, codeLeft)
	}
	s.leaving = true
	s.mu.Unlock()
	unresolved, err := s.leave(ctx, effectsUnresolved)
	s.mu.Lock()
	// A departure that was never sent, or that the engine refused because it
	// still works on a call, may be asked for again.
	var refused *failure.Error
	if errors.As(err, &refused) && refused.Code() == codeWorking {
		s.left = false
	}
	s.leaving = s.left
	s.mu.Unlock()
	return unresolved, err
}

func (s *session) leave(ctx context.Context, effectsUnresolved bool) (bool, error) {
	if err := s.drain(ctx); err != nil {
		return effectsUnresolved, err
	}
	s.mu.Lock()
	effectsUnresolved = effectsUnresolved || s.unresolved
	s.mu.Unlock()
	body, err := json.Marshal(wire.ComputerMemberLeave{EffectsUnresolved: effectsUnresolved})
	if err != nil {
		return effectsUnresolved, failure.New(failure.Refused, codeRequest)
	}
	_, err = s.accepted(ctx, methodLeave, body)
	return effectsUnresolved, err
}

// drain waits until every request but the waiting reads is answered.
func (s *session) drain(ctx context.Context) error {
	for {
		s.mu.Lock()
		under, changed := 0, s.changed
		for _, entry := range s.pending {
			if entry.method != methodObserve {
				under++
			}
		}
		s.mu.Unlock()
		if under == 0 {
			return nil
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return failure.Wrap(failure.Refused, codeCancelled, ctx.Err())
		case <-s.done:
			return failure.New(failure.Unavailable, codeUnavailable)
		}
	}
}

// accepted is the data of a call the engine did: any other answer is a failure
// of the kind its status says, under the engine's code.
func (s *session) accepted(ctx context.Context, method string, body []byte) ([]byte, error) {
	answer, err := s.exchange(ctx, method, "", body)
	if err != nil {
		return nil, err
	}
	switch answer.Status {
	case "ok":
		return answer.Data, nil
	case "refused", "unsupported":
		return nil, failure.New(failure.Refused, shown(answer.Code))
	case "unavailable":
		return nil, failure.New(failure.Unavailable, shown(answer.Code))
	default:
		return nil, failure.New(failure.Unknown, shown(answer.Code))
	}
}

var codeShape = regexp.MustCompile(`^[A-Za-z0-9_.]{1,128}$`)
var tokenShape = regexp.MustCompile(`[a-f0-9]{64}`)

// shown is a peer's code as an error may carry it: never free text, and never
// something that reads as a token.
func shown(code string) string {
	if !codeShape.MatchString(code) || tokenShape.MatchString(code) {
		return codeAnswer
	}
	return code
}

// exchange sends one request and waits for its answer.
func (s *session) exchange(ctx context.Context, method, operationID string, body []byte) (client.MemberAnswer, error) {
	entry := &pending{method: method, operationID: operationID, reply: make(chan reply, 1)}
	if err := s.send(ctx, entry, body); err != nil {
		return client.MemberAnswer{}, err
	}
	select {
	case got := <-entry.reply:
		return got.answer, got.err
	case <-ctx.Done():
	}
	// An answer that is already here stands.
	select {
	case got := <-entry.reply:
		return got.answer, got.err
	default:
	}
	s.doubt(entry)
	return client.MemberAnswer{}, failure.Wrap(failure.Unknown, codeCancelled, ctx.Err())
}

// send writes one request in its turn. Every error it returns before the write
// is a refusal; a write that fails leaves the outcome in entry.reply.
func (s *session) send(ctx context.Context, entry *pending, body []byte) error {
	cancelled := func() error { return failure.Wrap(failure.Refused, codeCancelled, ctx.Err()) }
	if ctx.Err() != nil {
		return cancelled()
	}
	select {
	case s.turn <- struct{}{}:
	case <-ctx.Done():
		return cancelled()
	case <-s.done:
		return failure.New(failure.Unavailable, codeUnavailable)
	}
	defer func() { <-s.turn }()
	if s.sequence == ^uint64(0) {
		return failure.New(failure.Unavailable, codeBusy)
	}
	id := s.requestID(s.sequence + 1)
	current := wire.Context{ProfileId: s.binding.ProfileId, BackendGeneration: s.binding.BackendGeneration}
	request := wire.Request{Jsonrpc: "2.0", Id: id, Method: entry.method, Params: wire.Call{Context: &current, Body: body}}
	if entry.operationID != "" {
		request.Params.OperationId = &entry.operationID
	}
	encoded, err := json.Marshal(request)
	if err != nil || len(encoded) > ipc.MaxFrameBytes || wire.Validate("Request", encoded) != nil {
		return failure.New(failure.Refused, codeRequest)
	}
	// The write is interrupted by the context from here on.
	if s.conn.SetWriteDeadline(time.Time{}) != nil {
		return failure.New(failure.Unavailable, codeUnavailable)
	}
	if err := s.admit(ctx, id, entry); err != nil {
		return err
	}
	s.sequence++
	interrupted := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		_ = s.conn.SetWriteDeadline(time.Unix(1, 0))
		close(interrupted)
	})
	err = ipc.WriteFrame(s.conn, encoded)
	if !stop() {
		<-interrupted
	}
	if err != nil {
		// Part of the frame may be out, so the stream cannot go on.
		s.end(failure.New(failure.Unknown, codeTransport))
	}
	return nil
}

// admit registers a request that is about to be written.
func (s *session) admit(ctx context.Context, id string, entry *pending) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case ctx.Err() != nil:
		return failure.Wrap(failure.Refused, codeCancelled, ctx.Err())
	case s.ended != nil:
		return failure.New(failure.Unavailable, codeUnavailable)
	case s.left, s.leaving && entry.method != methodLeave:
		return failure.New(failure.Refused, codeLeft)
	case len(s.pending) >= unanswered:
		return failure.New(failure.Unavailable, codeBusy)
	}
	if entry.operationID != "" {
		for _, other := range s.pending {
			if other.operationID == entry.operationID {
				return failure.New(failure.Refused, codeDuplicate)
			}
		}
	}
	s.pending[id] = entry
	s.left = s.left || entry.method == methodLeave
	return nil
}

func (s *session) requestID(sequence uint64) string {
	return "desktop-call:" + s.nonce + ":" + strconv.FormatUint(sequence, 10)
}

// doubt records an effect whose outcome its caller does not know.
func (s *session) doubt(entry *pending) {
	if entry.operationID == "" {
		return
	}
	s.mu.Lock()
	s.unresolved = true
	s.mu.Unlock()
}

// end is the one end of the connection: it closes the stream and leaves every
// unanswered request unknown.
func (s *session) end(why error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended != nil {
		return
	}
	s.ended = why
	close(s.done)
	for id, entry := range s.pending {
		delete(s.pending, id)
		s.unresolved = s.unresolved || entry.operationID != ""
		entry.reply <- reply{err: why}
	}
	_ = s.conn.Close()
}

// receive reads answers until the connection ends.
func (s *session) receive() {
	defer close(s.read)
	for {
		raw, err := ipc.ReadFrame(s.conn)
		if err != nil {
			code := codeTransport
			switch err {
			case io.EOF:
				code = codeEnded
			case ipc.ErrFrame:
				code = codeViolation
			}
			s.end(failure.New(failure.Unknown, code))
			return
		}
		if !s.deliver(raw) {
			s.end(failure.New(failure.Unknown, codeViolation))
			return
		}
	}
}

// deliver gives one answer to its request, false for one that no request of
// this connection can have.
func (s *session) deliver(raw []byte) bool {
	response, ok := decode(raw)
	if !ok || response.Id == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.pending[*response.Id]
	if !ok {
		return false
	}
	var got reply
	if result := response.Result; result != nil {
		if !s.correlates(result, *response.Id, entry.operationID) {
			return false
		}
		got.answer = client.MemberAnswer{Status: result.Status, Code: value(result.Code), RefusalReason: value(result.RefusalReason),
			NativeRefusalReason: value(result.NativeRefusalReason), Data: result.Data}
		s.unresolved = s.unresolved || entry.operationID != "" && uncertain(result)
	} else {
		// The server faults a request before any owner runs. A fault names no
		// operation, so an effect cannot be shown to be that one.
		if response.Error == nil || entry.operationID != "" {
			return false
		}
		got.err = failure.New(failure.Refused, codeProtocol)
	}
	delete(s.pending, *response.Id)
	close(s.changed)
	s.changed = make(chan struct{})
	entry.reply <- got
	return true
}

// correlates reports an answer that names its request and this backend.
func (s *session) correlates(result *wire.Outcome, id, operationID string) bool {
	return result.RequestId == id && value(result.OperationId) == operationID && (result.OperationId == nil) == (operationID == "") &&
		result.Context.ProfileId == s.binding.ProfileId && result.Context.BackendGeneration == s.binding.BackendGeneration
}

// decode admits one response of the closed wire.
func decode(raw []byte) (wire.Response, bool) {
	var response wire.Response
	ok := ipc.ValidateJSON(raw) == nil && wire.Validate("Response", raw) == nil && json.Unmarshal(raw, &response) == nil
	return response, ok
}

// uncertain reports an answer that leaves the effect's outcome open.
func uncertain(result *wire.Outcome) bool {
	var data struct {
		Phase any `json:"phase"`
	}
	return result.Status == "unknown" || json.Unmarshal(result.Data, &data) == nil && data.Phase == "outcome_unknown"
}

func value(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}
