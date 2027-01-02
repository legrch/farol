package connector

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/ipc"
)

// unanswered bounds the requests one connection has without an answer, as many
// as the server reads ahead of a call that waits for its turn.
const unanswered = 32

const (
	// The engine answers a call within its own lease of 15 s. leaseTime is that
	// lease and a margin for delivery. The lease starts when the engine reaches
	// the call, so an answer to a call sent before starts the wait anew, up to
	// longestTime in all. A call that expires ends the whole connection: it is
	// not given up while the engine may still answer.
	leaseTime   = 18 * time.Second
	longestTime = 30 * time.Second
	// turnTime is how long a request waits for one that is being written. A peer
	// that reads takes a frame far sooner.
	turnTime = 250 * time.Millisecond
)

// journalPrefix begins the methods of the operations log.
const journalPrefix = "operation.log."

const (
	methodJoin    = "computer.member.join"
	methodObserve = "computer.member.observe"
	methodLeave   = "computer.member.leave"
)

// session is one connection after its handshake. One goroutine reads it; each
// caller writes its own request in its turn.
type session struct {
	conn         net.Conn
	timers       clientport.Timers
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
	leaving bool
	left    bool
	// unresolved says that an effect of this connection has no known outcome.
	unresolved bool

	done chan struct{} // closed when the connection has ended
	read chan struct{} // closed when the reader has returned
}

type pending struct {
	method      string
	operationID string
	// sequence is the place among the requests of the connection.
	sequence uint64
	// reply takes exactly one value, so its sender never waits.
	reply chan reply
	// heard takes the news that the engine answered a request sent before.
	heard chan struct{}
	// settled is closed with the reply.
	settled chan struct{}
	// arrived, where set, is told of the reply first.
	arrived func()
	// withdrawn, once closed, keeps a request that is not written from being so.
	withdrawn <-chan struct{}
	// after, once closed, lets the request take its place, and placed, where set,
	// is told that it has it.
	after  <-chan struct{}
	placed func()
}

func newPending(method, operationID string) *pending {
	return &pending{
		method:      method,
		operationID: operationID,
		reply:       make(chan reply, 1),
		heard:       make(chan struct{}, 1),
		settled:     make(chan struct{}),
	}
}

// settle gives the one reply of a request that has left the pending ones.
func (p *pending) settle(got reply) {
	if p.arrived != nil {
		p.arrived()
	}
	p.reply <- got
	close(p.settled)
}

// leased says that the engine's lease bounds the wait. A read that the engine
// holds and a request of the log have the longest time alone.
func (p *pending) leased() bool {
	return p.method != methodObserve && !strings.HasPrefix(p.method, journalPrefix)
}

type reply struct {
	answer clientport.MemberAnswer
	err    error
}

func (s *session) Capabilities() []string {
	return slices.Clone(s.capabilities)
}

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

func (s *session) Observe(ctx context.Context, asked func()) (bool, error) {
	entry := newPending(methodObserve, "")
	if err := s.send(ctx, entry, []byte("{}")); err != nil {
		return false, err
	}
	asked()
	data, err := said(s.await(ctx, entry))
	if err != nil {
		return false, err
	}
	var state wire.ComputerMemberState
	if wire.Validate("ComputerMemberState", data) != nil || json.Unmarshal(data, &state) != nil {
		return false, failure.New(failure.Unknown, codeAnswer)
	}
	return state.Stopping, nil
}

func (s *session) Call(ctx context.Context, call clientport.MemberCall) (clientport.MemberAnswer, error) {
	// The membership has its own methods, and core those of the connection.
	if strings.HasPrefix(call.Method, "computer.member.") || strings.HasPrefix(call.Method, "core.") ||
		!wire.KnownMethod(call.Method) || wire.RequiresOperationID(call.Method) != (call.OperationID != "") ||
		ipc.ValidateJSON(call.Body) != nil {
		return clientport.MemberAnswer{}, failure.New(failure.Refused, codeRequest)
	}
	entry := newPending(call.Method, call.OperationID)
	entry.arrived, entry.withdrawn = call.Arrived, call.Withdrawn
	entry.after, entry.placed = call.After, call.Placed
	if err := s.send(ctx, entry, call.Body); err != nil {
		return clientport.MemberAnswer{}, err
	}
	return s.await(ctx, entry)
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

// drain waits until every request but the waiting reads and those of the log is
// answered. A log that does not answer holds up no departure.
func (s *session) drain(ctx context.Context) error {
	for {
		s.mu.Lock()
		under, changed := 0, s.changed
		for _, entry := range s.pending {
			if entry.leased() {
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
	return said(s.exchange(ctx, method, "", body))
}

func said(answer clientport.MemberAnswer, err error) ([]byte, error) {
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
func (s *session) exchange(ctx context.Context, method, operationID string, body []byte) (clientport.MemberAnswer, error) {
	entry := newPending(method, operationID)
	if err := s.send(ctx, entry, body); err != nil {
		return clientport.MemberAnswer{}, err
	}
	return s.await(ctx, entry)
}

// await gives the answer of a request that was sent.
func (s *session) await(ctx context.Context, entry *pending) (clientport.MemberAnswer, error) {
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
	return clientport.MemberAnswer{}, failure.Wrap(failure.Unknown, codeCancelled, ctx.Err())
}

// expire ends the connection when the engine does not answer a request in time.
func (s *session) expire(entry *pending) {
	longest, stopLongest := s.timers.Timer(longestTime)
	defer stopLongest()
	for {
		var lease <-chan time.Time
		stop := func() bool { return true }
		if entry.leased() {
			lease, stop = s.timers.Timer(leaseTime)
		}
		select {
		case <-entry.settled:
			stop()
			return
		case <-entry.heard:
			stop()
			continue
		case <-lease:
			// What was heard at the last moment counts.
			select {
			case <-entry.heard:
				continue
			default:
			}
		case <-longest:
			stop()
		}
		select {
		case <-entry.settled:
		default:
			s.end(failure.New(failure.Unknown, codeTimeout))
		}
		return
	}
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
	under := slices.SortedFunc(maps.Values(s.pending), func(a, b *pending) int { return cmp.Compare(a.sequence, b.sequence) })
	clear(s.pending)
	for _, entry := range under {
		s.unresolved = s.unresolved || entry.operationID != ""
		entry.settle(reply{err: why})
	}
	_ = s.conn.Close()
}

func value(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}
