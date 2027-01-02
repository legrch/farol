//go:build darwin || linux

package connector

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/fake"
)

// departed is what a leave failed with.
func departed(_ bool, err error) error { return err }

type result struct {
	answer clientport.MemberAnswer
	err    error
}

func start(ctx context.Context, member clientport.Member, call clientport.MemberCall) <-chan result {
	out := make(chan result, 1)
	go func() {
		answer, err := member.Call(ctx, call)
		out <- result{answer, err}
	}()
	return out
}

// until waits for a state of the session that no message announces.
func until(t *testing.T, member clientport.Member, holds func(*session) bool) {
	t.Helper()
	s := member.(*session)
	ctx := bounded(t)
	for {
		s.mu.Lock()
		ok := holds(s)
		s.mu.Unlock()
		if ok {
			return
		}
		if ctx.Err() != nil {
			t.Fatal("the state was never reached")
		}
		runtime.Gosched()
	}
}

func sequence(request wire.Request) string {
	return request.Id[strings.LastIndexByte(request.Id, ':')+1:]
}

func TestACallCancelledBeforeItIsWrittenIsRefusedAndNotSent(t *testing.T) {
	member, peer := joined(t)
	over, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := member.Call(over, write("op"))
	kind(t, err, failure.Refused, secret)
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	next := start(bounded(t), member, list(`{}`))
	request := peer.request()
	if sequence(request) != "2" || request.Method != "computer.workspace.list" {
		t.Fatal("the cancelled call took a place", request.Id, request.Method)
	}
	peer.reply(request, "ok", "", "")
	if got := <-next; got.err != nil || got.answer.Status != "ok" {
		t.Fatal(got)
	}
}

// The peer takes the first bytes of a large frame and no more, so the writer is
// inside its write and the next caller waits for its turn.
func TestCancellationWhileWritingIsUnknownAndWhileWaitingRefused(t *testing.T) {
	member, peer := joined(t)
	effect := start(bounded(t), member, write("before"))
	before := peer.request()
	writing, stop := context.WithCancel(bounded(t))
	large := start(writing, member, list(`{"v":"`+strings.Repeat("x", 900_000)+`"}`))
	var header [4]byte
	if _, err := io.ReadFull(peer.conn, header[:]); err != nil {
		t.Fatal(err)
	}
	waiting, give := context.WithCancel(bounded(t))
	second := start(waiting, member, write("op"))
	give()
	kind(t, (<-second).err, failure.Refused, secret)
	stop()
	kind(t, (<-large).err, failure.Unknown, secret)
	// Part of the frame is out, and the rest follows: an effect of another caller
	// still gets its answer, and the stream goes on.
	data := make([]byte, binary.BigEndian.Uint32(header[:]))
	var abandoned wire.Request
	if _, err := io.ReadFull(peer.conn, data); err != nil || json.Unmarshal(data, &abandoned) != nil || sequence(abandoned) != "3" {
		t.Fatal("the frame was cut", err, abandoned.Id)
	}
	peer.reply(before, "ok", "", "")
	if got := <-effect; got.err != nil || got.answer.Status != "ok" {
		t.Fatal(got)
	}
	peer.reply(abandoned, "ok", "", "")
	next := start(bounded(t), member, list(`{}`))
	request := peer.request()
	if sequence(request) != "4" {
		t.Fatal(request.Id)
	}
	peer.reply(request, "ok", "", "")
	if got := <-next; got.err != nil {
		t.Fatal(got.err)
	}
}

// A caller that left does not keep a peer that takes no frame: the connection
// still ends by the time that the request has.
func TestAPeerThatTakesNoFrameEndsTheConnection(t *testing.T) {
	member, peer, timers := timed(t)
	writing, stop := context.WithCancel(bounded(t))
	large := start(writing, member, list(`{"v":"`+strings.Repeat("x", 900_000)+`"}`))
	var header [4]byte
	if _, err := io.ReadFull(peer.conn, header[:]); err != nil {
		t.Fatal(err)
	}
	stop()
	kind(t, (<-large).err, failure.Unknown, secret)
	timers.Fire(armed(t, timers, longestTime, 1), time.Time{})
	<-member.Done()
	_, err := member.Call(bounded(t), list(`{}`))
	kind(t, err, failure.Unavailable, secret)
}

func TestALateAnswerIsDroppedAndNothingIsSentAgain(t *testing.T) {
	member, peer := joined(t)
	giving, give := context.WithCancel(bounded(t))
	first := start(giving, member, write("op"))
	abandoned := peer.request()
	give()
	kind(t, (<-first).err, failure.Unknown, secret)
	second := start(bounded(t), member, list(`{}`))
	request := peer.request()
	if sequence(request) != "3" || request.Method != "computer.workspace.list" {
		t.Fatal("sent again", request.Id, request.Method)
	}
	peer.reply(abandoned, "ok", "", "")
	peer.reply(request, "ok", "", `{"n":2}`)
	if got := <-second; got.err != nil || string(got.answer.Data) != `{"n":2}` {
		t.Fatal(got)
	}
	// The effect stays unresolved, whatever the late answer said.
	left := make(chan error, 1)
	go func() { left <- departed(member.Leave(bounded(t), false)) }()
	leave := peer.request()
	if leave.Method != methodLeave || string(leave.Params.Body) != `{"effectsUnresolved":true}` {
		t.Fatal(leave.Method, string(leave.Params.Body))
	}
	peer.reply(leave, "ok", "", "{}")
	if err := <-left; err != nil {
		t.Fatal(err)
	}
}

func TestConcurrentCallsAreCorrelated(t *testing.T) {
	member, peer := joined(t)
	const calls = 16
	results := map[string]<-chan result{}
	for i := range calls {
		body := fmt.Sprintf(`{"n":%d}`, i)
		results[body] = start(bounded(t), member, list(body))
	}
	var requests []wire.Request
	for i := range calls {
		request := peer.request()
		if sequence(request) != fmt.Sprint(i+2) {
			t.Fatal("out of order", request.Id)
		}
		requests = append(requests, request)
	}
	for i := calls - 1; i >= 0; i-- {
		peer.reply(requests[i], "ok", "", string(requests[i].Params.Body))
	}
	for body, out := range results {
		if got := <-out; got.err != nil || string(got.answer.Data) != body {
			t.Fatal(body, got)
		}
	}
}

func TestAnswersAreTheEnginesOwn(t *testing.T) {
	member, peer := joined(t)
	for _, status := range []string{"refused", "unavailable", "unsupported", "unknown"} {
		out := start(bounded(t), member, list(`{}`))
		peer.reply(peer.request(), status, "some_code", "")
		if got := <-out; got.err != nil || got.answer.Status != status || got.answer.Code != "some_code" {
			t.Fatal(status, got)
		}
	}
	// A fault names no operation and runs no owner: refused, the stream stays.
	out := start(bounded(t), member, list(`{}`))
	request := peer.request()
	peer.send(encoded(t, wire.Response{
		Jsonrpc: "2.0",
		Id:      &request.Id,
		Error: &wire.Fault{
			Code:    -32602,
			Message: secret,
		},
	}))
	kind(t, (<-out).err, failure.Refused, secret)
	select {
	case <-member.Done():
		t.Fatal("the stream ended")
	default:
	}
}

func TestJoinObserveAndLeaveClassifyTheAnswer(t *testing.T) {
	member, peer := joined(t)
	kind(t, member.Join(bounded(t), "not-a-digest"), failure.Refused, secret)
	for status, want := range map[string]failure.Kind{
		"refused":     failure.Refused,
		"unsupported": failure.Refused,
		"unavailable": failure.Unavailable,
		"unknown":     failure.Unknown,
	} {
		ended := make(chan error, 1)
		go func() { ended <- member.Join(bounded(t), strings.Repeat("d", 64)) }()
		peer.reply(peer.request(), status, "COMPUTER_MCP_CODE", "")
		err := <-ended
		kind(t, err, want, secret)
		if err.Error() != "COMPUTER_MCP_CODE" {
			t.Fatal(err)
		}
	}
	// A code that could be a token or free text is not repeated.
	for _, code := range []string{secret, "free text " + secret} {
		ended := make(chan error, 1)
		go func() { _, err := member.Observe(bounded(t), func() {}); ended <- err }()
		peer.reply(peer.request(), "refused", code, "")
		kind(t, <-ended, failure.Refused, secret)
	}
	ended := make(chan error, 1)
	go func() { _, err := member.Observe(bounded(t), func() {}); ended <- err }()
	peer.reply(peer.request(), "ok", "", `{"stopping":"yes"}`)
	kind(t, <-ended, failure.Unknown, secret)
}

func TestAnAnswerThatDoesNotFitEndsTheSession(t *testing.T) {
	framed := func(change func(*wire.Response)) func(*peer, wire.Request) {
		return func(p *peer, request wire.Request) {
			response := answerOf(request, "ok", "", "")
			change(&response)
			p.send(encoded(t, response))
		}
	}
	raw := func(data []byte) func(*peer, wire.Request) {
		return func(p *peer, _ wire.Request) { _, _ = p.conn.Write(data) }
	}
	body := func(text string) []byte {
		return append(binary.BigEndian.AppendUint32(nil, uint32(len(text))), text...)
	}
	other := "desktop-call:other:2"
	for name, test := range map[string]struct {
		code   string
		damage func(*peer, wire.Request)
	}{
		"wrong id":          {codeCrossedID, framed(func(r *wire.Response) { r.Id, r.Result.RequestId = &other, other })},
		"null id":           {codeCrossedID, framed(func(r *wire.Response) { r.Id = nil })},
		"crossed request":   {codeCrossed, framed(func(r *wire.Response) { r.Result.RequestId = other })},
		"wrong profile":     {codeCrossed, framed(func(r *wire.Response) { r.Result.Context.ProfileId = "other" })},
		"wrong generation":  {codeCrossed, framed(func(r *wire.Response) { r.Result.Context.BackendGeneration = "other" })},
		"wrong operation":   {codeCrossed, framed(func(r *wire.Response) { text := "other"; r.Result.OperationId = &text })},
		"missing operation": {codeCrossed, framed(func(r *wire.Response) { r.Result.OperationId = nil })},
		"fault of an effect": {codeUncorrelated, framed(func(r *wire.Response) {
			r.Result, r.Error = nil, &wire.Fault{
				Code:    -32600,
				Message: "no",
			}
		})},
		"neither":         {codeResponse, framed(func(r *wire.Response) { r.Result = nil })},
		"malformed":       {codeViolation, raw(body(`{`))},
		"duplicate key":   {codeViolation, raw(body(`{"jsonrpc":"2.0","jsonrpc":"2.0"}`))},
		"unknown field":   {codeResponse, raw(body(`{"jsonrpc":"2.0","id":null,"extra":1}`))},
		"empty frame":     {codeViolation, raw([]byte{0, 0, 0, 0})},
		"oversized frame": {codeViolation, raw([]byte{0, 0x10, 0, 1})},
		// The wire takes neither for a response, so the Node adapter says so too.
		"missing id":       {codeResponse, raw(body(`{"jsonrpc":"2.0","error":{"code":-32600,"message":"no"}}`))},
		"not the protocol": {codeResponse, raw(body(`{"jsonrpc":"1.0","id":null,"error":{"code":-32600,"message":"no"}}`))},
		"a list":           {codeResponse, raw(body(`[]`))},
		"truncated header": {codeTruncated, func(p *peer, _ wire.Request) { _, _ = p.conn.Write([]byte{0, 0}); _ = p.conn.Close() }},
		"truncated frame":  {codeTruncated, func(p *peer, _ wire.Request) { _, _ = p.conn.Write([]byte{0, 0, 0, 9, '{'}); _ = p.conn.Close() }},
		"end of stream":    {codeEnded, func(p *peer, _ wire.Request) { _ = p.conn.Close() }},
	} {
		t.Run(name, func(t *testing.T) {
			member, peer := joined(t)
			effect := start(bounded(t), member, write("op"))
			request := peer.request()
			read := start(bounded(t), member, list(`{}`))
			peer.request()
			test.damage(peer, request)
			for _, out := range []<-chan result{effect, read} {
				err := (<-out).err
				kind(t, err, failure.Unknown, secret)
				coded(t, err, test.code)
			}
			<-member.Done()
			if test.code != codeTruncated && test.code != codeEnded {
				peer.gone()
			}
			_, err := member.Call(bounded(t), list(`{}`))
			kind(t, err, failure.Unavailable, secret)
		})
	}
}

func TestAnAnswerGivenTwiceEndsTheSession(t *testing.T) {
	member, peer := joined(t)
	out := start(bounded(t), member, list(`{}`))
	request := peer.request()
	peer.reply(request, "ok", "", "")
	peer.reply(request, "ok", "", "")
	if got := <-out; got.err != nil {
		t.Fatal(got.err)
	}
	<-member.Done()
}

func TestWhatCannotBeSentIsRefusedBeforeItTakesAPlace(t *testing.T) {
	member, peer := joined(t)
	for name, call := range map[string]clientport.MemberCall{
		"member method":       {Method: methodLeave, Body: []byte(`{}`)},
		"core method":         {Method: "core.status", Body: []byte(`{}`)},
		"unknown method":      {Method: "computer.nothing", Body: []byte(`{}`)},
		"effect without id":   {Method: "computer.workspace.write", Body: []byte(`{}`)},
		"read with id":        {Method: "computer.workspace.list", OperationID: "op", Body: []byte(`{}`)},
		"invalid operation":   write("not an id"),
		"no body":             {Method: "computer.workspace.list"},
		"duplicate body key":  list(`{"a":1,"a":2}`),
		"over the frame size": list(`{"v":"` + strings.Repeat("x", 1<<20) + `"}`),
	} {
		_, err := member.Call(bounded(t), call)
		if err == nil {
			t.Fatal("sent", name)
		}
		kind(t, err, failure.Refused, secret)
	}
	out := start(bounded(t), member, write("op"))
	request := peer.request()
	if sequence(request) != "2" {
		t.Fatal(request.Id)
	}
	_, err := member.Call(bounded(t), write("op"))
	kind(t, err, failure.Refused, secret)
	peer.reply(request, "ok", "", "")
	<-out
}

// Calls given up are still unanswered, and count until their answer is here.
func TestTheUnansweredCallsAreBounded(t *testing.T) {
	member, peer := joined(t)
	ctx, cancel := context.WithCancel(bounded(t))
	var results []<-chan result
	var requests []wire.Request
	for range unanswered {
		results = append(results, start(ctx, member, list(`{}`)))
		requests = append(requests, peer.request())
	}
	cancel()
	for _, out := range results {
		kind(t, (<-out).err, failure.Unknown, secret)
	}
	_, err := member.Call(bounded(t), list(`{}`))
	kind(t, err, failure.Unavailable, secret)
	peer.reply(requests[0], "ok", "", "")
	until(t, member, func(s *session) bool { return len(s.pending) == unanswered-1 })
	out := start(bounded(t), member, list(`{}`))
	peer.reply(peer.request(), "ok", "", "")
	if got := <-out; got.err != nil {
		t.Fatal(got.err)
	}
}

func TestLeaveWaitsForTheOtherCallsButNotAReadThatWaits(t *testing.T) {
	member, peer := joined(t)
	observed := make(chan error, 1)
	go func() { _, err := member.Observe(bounded(t), func() {}); observed <- err }()
	peer.request()
	out := start(bounded(t), member, write("op"))
	request := peer.request()

	// Given up while it drains, the leave is not sent and may be asked again.
	giving, give := context.WithCancel(bounded(t))
	ended := make(chan error, 1)
	go func() { ended <- departed(member.Leave(giving, false)) }()
	until(t, member, func(s *session) bool { return s.leaving })
	kind(t, departed(member.Leave(bounded(t), false)), failure.Refused, secret)
	_, err := member.Call(bounded(t), list(`{}`))
	kind(t, err, failure.Refused, secret)
	give()
	kind(t, <-ended, failure.Refused, secret)

	go func() { ended <- departed(member.Leave(bounded(t), false)) }()
	until(t, member, func(s *session) bool { return s.leaving && !s.left })
	peer.reply(request, "ok", "", "")
	<-out
	leave := peer.request()
	if leave.Method != methodLeave || sequence(leave) != "4" || string(leave.Params.Body) != `{"effectsUnresolved":false}` {
		t.Fatal(leave.Id, leave.Method, string(leave.Params.Body))
	}
	peer.reply(leave, "refused", "COMPUTER_MCP_MEMBER_BUSY", "")
	kind(t, <-ended, failure.Refused, secret)
	// Asked again only because the engine was still at work.
	go func() { ended <- departed(member.Leave(bounded(t), false)) }()
	peer.reply(peer.request(), "refused", "COMPUTER_MCP_MEMBER_REVOKED", "")
	kind(t, <-ended, failure.Refused, secret)
	kind(t, departed(member.Leave(bounded(t), false)), failure.Refused, secret)
	if err := member.Close(); err != nil {
		t.Fatal(err)
	}
	kind(t, <-observed, failure.Unknown, secret)
	if data, err := io.ReadAll(peer.conn); err != nil || len(data) != 0 {
		t.Fatal("sent after the leave", len(data), err)
	}
}

// An answer that itself says the outcome is open marks the departure.
func TestAnOpenOutcomeMarksTheDeparture(t *testing.T) {
	for name, answer := range map[string][2]string{
		"status": {"unknown", ""},
		"phase":  {"ok", `{"phase":"outcome_unknown"}`},
	} {
		t.Run(name, func(t *testing.T) {
			member, peer := joined(t)
			out := start(bounded(t), member, write("op"))
			peer.reply(peer.request(), answer[0], "", answer[1])
			<-out
			left := make(chan error, 1)
			go func() {
				told, err := member.Leave(bounded(t), false)
				if !told {
					t.Error("the caller does not know what the engine was told")
				}
				left <- err
			}()
			leave := peer.request()
			var body wire.ComputerMemberLeave
			if json.Unmarshal(leave.Params.Body, &body) != nil || !body.EffectsUnresolved {
				t.Fatal(string(leave.Params.Body))
			}
			peer.reply(leave, "ok", "", "{}")
			if err := <-left; err != nil {
				t.Fatal(err)
			}
		})
	}
}

// Whoever hears that a call failed must find the connection ended already.
func TestTheEndIsKnownBeforeACallHearsOfIt(t *testing.T) {
	member, peer := joined(t)
	out := start(bounded(t), member, write("op"))
	peer.request()
	if err := peer.conn.Close(); err != nil {
		t.Fatal(err)
	}
	got := <-out
	select {
	case <-member.Done():
	default:
		t.Error("the connection still looks alive")
	}
	kind(t, got.err, failure.Unknown, secret)
	var classified *failure.Error
	if !errors.As(got.err, &classified) || classified.Code() != codeEnded {
		t.Fatal(got.err)
	}
}

func TestCloseLeavesNothingBehind(t *testing.T) {
	member, peer := joined(t)
	out := start(bounded(t), member, list(`{}`))
	peer.request()
	for range 2 {
		if err := member.Close(); err != nil {
			t.Fatal(err)
		}
	}
	<-member.Done()
	kind(t, (<-out).err, failure.Unknown, secret)
	peer.gone()
	kind(t, departed(member.Leave(bounded(t), false)), failure.Unavailable, secret)
	// No goroutine of a session stays. One that has signalled its end may still
	// be returning.
	stacks := make([]byte, 1<<20)
	for deadline := bounded(t); ; runtime.Gosched() {
		all := string(stacks[:runtime.Stack(stacks, true)])
		if !strings.Contains(all, "(*session).receive") {
			break
		}
		if d, _ := deadline.Deadline(); time.Now().After(d) {
			t.Fatal("the reader stayed")
		}
	}
}

// timed is a member whose waits the test ends, after the peer greeted it.
func timed(t *testing.T) (clientport.Member, *peer, *fake.Timers) {
	t.Helper()
	listener, endpoint := listen(t)
	accepted := make(chan *peer, 1)
	go func() {
		p := accept(t, listener)
		if p != nil {
			p.greet()
		}
		accepted <- p
	}()
	timers := &fake.Timers{}
	member, err := Entry{Timers: timers}.Open(bounded(t), endpoint)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = member.Close() })
	return member, <-accepted, timers
}

// asked is how many timers of this length were asked for.
func asked(timers *fake.Timers, length time.Duration) (count int) {
	for _, one := range timers.Durations() {
		if one == length {
			count++
		}
	}
	return count
}

// armed waits until a timer of this length was asked for the nth time.
func armed(t *testing.T, timers *fake.Timers, length time.Duration, nth int) int {
	t.Helper()
	for ctx := bounded(t); ctx.Err() == nil; time.Sleep(time.Millisecond) {
		left := nth
		for i, one := range timers.Durations() {
			if one == length {
				if left--; left == 0 {
					return i
				}
			}
		}
	}
	t.Fatalf("no timer %d of %v in %v", nth, length, timers.Durations())
	return 0
}

// expired is what each request that the peer took and never answered ends with.
func expired(t *testing.T, err error) {
	t.Helper()
	var classified *failure.Error
	if !errors.As(err, &classified) || classified.Kind() != failure.Unknown || classified.Code() != "response_timeout" {
		t.Error(err)
	}
}

// An answer that does not come ends the connection with every request on it,
// each unknown, after the lease or, however often it is renewed, at the end.
func TestARequestThatIsNotAnsweredEndsTheConnection(t *testing.T) {
	for _, length := range []time.Duration{leaseTime, longestTime} {
		member, p, timers := timed(t)
		known := asked(timers, length)
		ended := make(chan error, 1)
		go func() { _, err := member.Call(context.Background(), write("op-1")); ended <- err }()
		p.request()
		timers.Fire(armed(t, timers, length, known+1), time.Time{})
		expired(t, <-ended)
		<-member.Done()
	}
}

// The engine's lease of a request starts when it reaches it: an answer to one
// sent before starts the wait anew, and one to a later request does not.
func TestAnEarlierAnswerRenewsTheLease(t *testing.T) {
	member, p, timers := timed(t)
	first, second := make(chan error, 1), make(chan error, 1)
	known := asked(timers, leaseTime)
	go func() { _, err := member.Call(context.Background(), list("{}")); first <- err }()
	one := p.request()
	armed(t, timers, leaseTime, known+1)
	go func() { _, err := member.Call(context.Background(), list("{}")); second <- err }()
	p.request()
	secondLease := armed(t, timers, leaseTime, known+2)
	p.reply(one, "ok", "", "{}")
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	renewed := armed(t, timers, leaseTime, known+3)
	if timers.Fire(secondLease, time.Time{}) {
		t.Fatal("an ended wait still runs")
	}
	timers.Fire(renewed, time.Time{})
	expired(t, <-second)
}

// The engine holds a read about a Stop for up to 25 s, and the log is no reason
// to give up a connection sooner: neither has a lease.
func TestOnlyLeasedRequestsHaveALease(t *testing.T) {
	for method, want := range map[string]bool{
		methodObserve:             false,
		"operation.log.append":    false,
		"computer.workspace.list": true,
	} {
		if got := (&pending{method: method}).leased(); got != want {
			t.Errorf("%s: %v", method, got)
		}
	}
}

// The outcomes of a connection that ends under several calls arrive one after
// the other in the order the calls were sent, each before its Call returns.
func TestOutcomesArriveInOrder(t *testing.T) {
	member, p := joined(t)
	const count = 16
	var arrived []int
	ended := make(chan error, count)
	for i := range count {
		call := list("{}")
		call.Arrived = func() { arrived = append(arrived, i) }
		go func() { _, err := member.Call(context.Background(), call); ended <- err }()
		p.request()
	}
	_ = p.conn.Close()
	for range count {
		<-ended
	}
	for i := range count {
		if len(arrived) != count || arrived[i] != i {
			t.Fatal(arrived)
		}
	}
}
