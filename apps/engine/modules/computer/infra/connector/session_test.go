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
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// departed is what a leave failed with.
func departed(_ bool, err error) error { return err }

type result struct {
	answer client.MemberAnswer
	err    error
}

func start(ctx context.Context, member client.Member, call client.MemberCall) <-chan result {
	out := make(chan result, 1)
	go func() {
		answer, err := member.Call(ctx, call)
		out <- result{answer, err}
	}()
	return out
}

// until waits for a state of the session that no message announces.
func until(t *testing.T, member client.Member, holds func(*session) bool) {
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
	// Part of a frame is out, so the stream is over.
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
	peer.send(encoded(t, wire.Response{Jsonrpc: "2.0", Id: &request.Id, Error: &wire.Fault{Code: -32602, Message: secret}}))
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
	for status, want := range map[string]failure.Kind{"refused": failure.Refused, "unsupported": failure.Refused, "unavailable": failure.Unavailable, "unknown": failure.Unknown} {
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
		go func() { _, err := member.Observe(bounded(t)); ended <- err }()
		peer.reply(peer.request(), "refused", code, "")
		kind(t, <-ended, failure.Refused, secret)
	}
	ended := make(chan error, 1)
	go func() { _, err := member.Observe(bounded(t)); ended <- err }()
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
	for name, damage := range map[string]func(*peer, wire.Request){
		"wrong id":           framed(func(r *wire.Response) { r.Id, r.Result.RequestId = &other, other }),
		"null id":            framed(func(r *wire.Response) { r.Id = nil }),
		"crossed request":    framed(func(r *wire.Response) { r.Result.RequestId = other }),
		"wrong profile":      framed(func(r *wire.Response) { r.Result.Context.ProfileId = "other" }),
		"wrong generation":   framed(func(r *wire.Response) { r.Result.Context.BackendGeneration = "other" }),
		"wrong operation":    framed(func(r *wire.Response) { text := "other"; r.Result.OperationId = &text }),
		"missing operation":  framed(func(r *wire.Response) { r.Result.OperationId = nil }),
		"fault of an effect": framed(func(r *wire.Response) { r.Result, r.Error = nil, &wire.Fault{Code: -32600, Message: "no"} }),
		"neither":            framed(func(r *wire.Response) { r.Result = nil }),
		"malformed":          raw(body(`{`)),
		"duplicate key":      raw(body(`{"jsonrpc":"2.0","jsonrpc":"2.0"}`)),
		"unknown field":      raw(body(`{"jsonrpc":"2.0","id":null,"extra":1}`)),
		"empty frame":        raw([]byte{0, 0, 0, 0}),
		"oversized frame":    raw([]byte{0, 0x10, 0, 1}),
		"truncated frame":    func(p *peer, _ wire.Request) { _, _ = p.conn.Write([]byte{0, 0, 0, 9, '{'}); _ = p.conn.Close() },
		"end of stream":      func(p *peer, _ wire.Request) { _ = p.conn.Close() },
	} {
		t.Run(name, func(t *testing.T) {
			member, peer := joined(t)
			effect := start(bounded(t), member, write("op"))
			request := peer.request()
			read := start(bounded(t), member, list(`{}`))
			peer.request()
			damage(peer, request)
			kind(t, (<-effect).err, failure.Unknown, secret)
			kind(t, (<-read).err, failure.Unknown, secret)
			<-member.Done()
			if name != "truncated frame" && name != "end of stream" {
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
	for name, call := range map[string]client.MemberCall{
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
	go func() { _, err := member.Observe(bounded(t)); observed <- err }()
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
	for name, answer := range map[string][2]string{"status": {"unknown", ""}, "phase": {"ok", `{"phase":"outcome_unknown"}`}} {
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
