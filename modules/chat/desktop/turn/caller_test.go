package turn

// Actual Chat owner and adapter; injected browser and storage. The same routes
// over the framed transport with Computer composed stay with boot.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/chat/infra/gate"
	"github.com/legrch/farol/modules/chat/infra/responses"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/desktop"
)

type callerFixture struct {
	*chatFixture
	caller *Caller
}

func withCaller(f *chatFixture) *callerFixture {
	return &callerFixture{chatFixture: f, caller: NewCaller(f.ingress, responses.Encode)}
}

func newCallerFixture(t *testing.T) *callerFixture {
	t.Helper()
	return withCaller(newChatFixture(t))
}

func chatCallerInput(h Handle) wire.ChatCallerBegin {
	identity := `{"rootTurnId":"root","sessionId":"session","threadId":"thread","turnId":"turn"}`
	hash := sha256.Sum256([]byte(identity))
	tag := hex.EncodeToString(hash[:])[:16]
	return wire.ChatCallerBegin{HandleId: h.ID, ProducerOperationId: "producer-operation", RelayBinding: strings.Repeat("a", 64), RequestSHA256: strings.Repeat("b", 64), Scope: wire.ChatCallerScope{SessionId: "session", ThreadId: "thread", TurnId: "turn", RootTurnId: "root", Model: "chatgpt"}, Call: wire.ChatCallerFunction{ItemId: "fc_original", CallId: "farol_call_" + tag + strings.Repeat("c", 16), Name: "read_file", Arguments: `{"path":"note.md"}`}}
}

func chatCallerAccept(token wire.ChatCallerHandle, in wire.ChatCallerBegin) wire.ChatCallerAccept {
	return wire.ChatCallerAccept{Handle: token, Scope: in.Scope, Calls: []wire.ChatCallerFunction{in.Call}, Outputs: []wire.ChatCallerFunctionOutput{{CallId: in.Call.CallId, Raw: json.RawMessage(`[{"type":"input_text","text":"external 🍐 output"}]`)}}}
}

func callerWireCall(t *testing.T, f *callerFixture, method, operation, body string) (*desktop.Outcome, error) {
	t.Helper()
	route, exists := f.caller.Methods()[method]
	if !exists || route.Handle == nil {
		t.Fatal("caller route missing", method)
	}
	return route.Handle(context.Background(), desktop.Request{RequestID: "caller-test", OperationID: operation, Body: []byte(body)})
}

func callerData[T any](t *testing.T, f *callerFixture, method, operation, body, shape string) T {
	t.Helper()
	out, err := callerWireCall(t, f, method, operation, body)
	var value T
	if err != nil || out == nil || out.Status != "ok" || wire.Validate(shape, out.Data) != nil || json.Unmarshal(out.Data, &value) != nil {
		t.Fatal(method, operation, out, err)
	}
	return value
}

func callerNotOK(t *testing.T, f *callerFixture, method, operation, body string) {
	t.Helper()
	if out, err := callerWireCall(t, f, method, operation, body); err == nil && (out == nil || out.Status == "ok") {
		t.Fatal("unexpected positive reply", method, operation, out)
	}
}

func TestCallerMethodSetIsSerial(t *testing.T) {
	var got []string
	for name, method := range newCallerFixture(t).caller.Methods() {
		if method.Handle == nil || method.AfterReply != nil || method.Concurrent {
			t.Fatal("method shape changed", name)
		}
		got = append(got, name)
	}
	slices.Sort(got)
	want := []string{"begin", "check", "claim", "issue", "output", "return"}
	for i := range want {
		want[i] = "chat.caller." + want[i]
	}
	if !slices.Equal(got, want) {
		t.Fatal(got)
	}
}

// Every effect requires an operation identity, the observation refuses one and
// no refused envelope reaches the table.
func TestCallerRefusesEnvelopes(t *testing.T) {
	f := newCallerFixture(t)
	h := f.start(t, "envelope-caller", chatInput(true))
	token := callerData[wire.ChatCallerHandle](t, f, "chat.caller.begin", "begin", wireJSON(t, chatCallerInput(h)), "ChatCallerHandle")
	bodies := map[string]any{
		"begin":  chatCallerInput(h),
		"check":  token,
		"claim":  token,
		"issue":  token,
		"output": chatCallerAccept(token, chatCallerInput(h)),
		"return": wire.ChatCallerReceipt{ReceiptId: "receipt", Handle: token, OutputSHA256: strings.Repeat("d", 64), OutputBytes: "1"},
	}
	for name, body := range bodies {
		right, wrong := "operation", ""
		if name == "check" {
			right, wrong = "", "operation"
		}
		for kind, c := range map[string][2]string{"operation": {wrong, wireJSON(t, body)}, "shape": {right, `{"unexpected":"x"}`}} {
			out, err := callerWireCall(t, f, "chat.caller."+name, c[0], c[1])
			if err != nil || out == nil || out.Status != "refused" || out.Code != "invalid_ingress_request" || len(out.Data) != 0 {
				t.Fatal(name, kind, out, err)
			}
		}
	}
	record := f.caller.records[token.TicketId]
	if record.claimed || record.issueAttempted || record.outputAttempted || record.returnAttempted {
		t.Fatal("a refused envelope spent an attempt")
	}
}

// The former 1,024-record ceiling refused every later caller round of a
// backend lifetime. Records are retained, never counted against a bound.
func TestChatCallerWireOutlivesFormerLifetimeRecordBudget(t *testing.T) {
	f := newCallerFixture(t)
	h := f.start(t, "budget-caller", chatInput(true))
	for n := range 1500 {
		f.caller.records[fmt.Sprintf("settled-%d", n)] = &callerRecord{}
		f.caller.handles[fmt.Sprintf("settled-handle-%d", n)] = true
	}
	in := chatCallerInput(h)
	token := callerData[wire.ChatCallerHandle](t, f, "chat.caller.begin", "begin", wireJSON(t, in), "ChatCallerHandle")
	if token.TicketId == "" || token.HandleId != h.ID {
		t.Fatal("round past the former budget was refused", token)
	}
	// Settle a real record past the former budget. The record keeps its key and
	// every later step on the ticket behaves as it always did.
	callerData[wire.Empty](t, f, "chat.caller.claim", "claim", wireJSON(t, token), "Empty")
	out := callerData[wire.ChatCallerOutput](t, f, "chat.caller.output", "output", wireJSON(t, chatCallerAccept(token, in)), "ChatCallerOutput")
	callerData[wire.Empty](t, f, "chat.caller.return", "return", wireJSON(t, out.Receipt), "Empty")
	if f.caller.records[token.TicketId] == nil || len(f.caller.records) != 1501 {
		t.Fatal("returned record left the table", len(f.caller.records))
	}
	callerNotOK(t, f, "chat.caller.return", "return-again", wireJSON(t, out.Receipt))
	callerNotOK(t, f, "chat.caller.check", "", wireJSON(t, token))
	// The one-call-per-handle tombstone is unchanged.
	in.ProducerOperationId = "replacement"
	callerNotOK(t, f, "chat.caller.begin", "replacement", wireJSON(t, in))
}

// One begun ticket over a live tool round, driven without the transport so the
// table's own refusals are observable.
func chatCallerTicket(t *testing.T) (*callerFixture, Handle, wire.ChatCallerBegin, wire.ChatCallerHandle) {
	t.Helper()
	f := newCallerFixture(t)
	h := f.start(t, "table-caller", chatInput(true))
	in := chatCallerInput(h)
	token, err := f.caller.begin(context.Background(), in)
	if err != nil || token == nil {
		t.Fatal("begin", err)
	}
	return f, h, in, *token
}
func chatCallerRefused(t *testing.T, step string, err error, code string) {
	t.Helper()
	if err == nil || err.Error() != code {
		t.Fatal(step, "want", code, "got", err)
	}
}
func chatCallerCancelled() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

func TestChatCallerWireInstallsTombstoneAndRecordBeforeOwnerBegin(t *testing.T) {
	f := newCallerFixture(t)
	h := f.start(t, "install-caller", chatInput(true))
	s := f.caller
	seen := false
	f.journal.after = func(kind string) {
		if kind != "request-computer" {
			return
		}
		seen = true
		if !s.mu.TryLock() {
			t.Fatal("table lock held across the owner call")
		}
		defer s.mu.Unlock()
		if !s.handles[h.ID] || len(s.records) != 1 {
			t.Fatal("owner entered before the tombstone and record", s.handles, len(s.records))
		}
		for _, record := range s.records {
			if record.call != nil {
				t.Fatal("call published before the owner answered")
			}
		}
	}
	token, err := s.begin(context.Background(), chatCallerInput(h))
	if err != nil || !seen || s.records[token.TicketId] == nil || s.records[token.TicketId].call == nil {
		t.Fatal(err, seen)
	}
}

func TestChatCallerWireFailedBeginKeepsTombstoneWithoutCall(t *testing.T) {
	for _, kind := range []string{"owner refusal", "unknown publication"} {
		t.Run(kind, func(t *testing.T) {
			f := newCallerFixture(t)
			h := f.start(t, "failed-begin", chatInput(true))
			s := f.caller
			in := chatCallerInput(h)
			if kind == "unknown publication" {
				f.journal.fail = "request-computer"
			} else {
				in.Call.CallId = "farol_call_" + strings.Repeat("0", 32)
			}
			if token, err := s.begin(context.Background(), in); token != nil || err == nil {
				t.Fatal("failed begin published a ticket", token, err)
			}
			if len(s.records) != 1 || !s.handles[h.ID] {
				t.Fatal("tombstone lost", len(s.records))
			}
			for _, record := range s.records {
				if record.call != nil {
					t.Fatal("failed begin published a call")
				}
				chatCallerRefused(t, "unpublished ticket", s.claim(context.Background(), record.token), "chat_caller_handle_crossed")
			}
			if kind == "owner refusal" {
				token, err := s.begin(context.Background(), chatCallerInput(h))
				chatCallerRefused(t, "replacement", err, "chat_caller_already_selected")
				if token != nil || len(s.records) != 1 || f.count("request-computer") != 0 {
					t.Fatal("replacement adopted the handle")
				}
			}
		})
	}
}

func TestChatCallerWireRefusesBeforeTombstone(t *testing.T) {
	f := newCallerFixture(t)
	s := f.caller
	created, err := f.ingress.create(context.Background(), "unsent", chatInput(true))
	if err != nil {
		t.Fatal(err)
	}
	unsent, err := f.ingress.Get(created.HandleId)
	if err != nil {
		t.Fatal(err)
	}
	if token, err := s.begin(context.Background(), chatCallerInput(unsent)); token != nil || err == nil {
		t.Fatal("turn without Computer context", err)
	}
	unsent.ID = "unowned"
	_, err = s.begin(context.Background(), chatCallerInput(unsent))
	chatCallerRefused(t, "unknown handle", err, "chat_handle_refused")
	if len(s.handles) != 0 || len(s.records) != 0 {
		t.Fatal("refused begin spent the handle", s.handles)
	}
}

func TestChatCallerWireComparesTheWholeTicket(t *testing.T) {
	f, _, _, token := chatCallerTicket(t)
	s := f.caller
	for name, cross := range map[string]func(*wire.ChatCallerHandle){
		"ticket":   func(h *wire.ChatCallerHandle) { h.TicketId = "other" },
		"handle":   func(h *wire.ChatCallerHandle) { h.HandleId = "other" },
		"producer": func(h *wire.ChatCallerHandle) { h.ProducerOperationId = "other" },
		"call":     func(h *wire.ChatCallerHandle) { h.CallId = "other" },
		"relay":    func(h *wire.ChatCallerHandle) { h.RelayBinding = strings.Repeat("d", 64) },
		"request":  func(h *wire.ChatCallerHandle) { h.RequestSHA256 = strings.Repeat("d", 64) },
	} {
		crossed := token
		cross(&crossed)
		chatCallerRefused(t, name, s.check(context.Background(), crossed), "chat_caller_handle_crossed")
		chatCallerRefused(t, name, s.claim(context.Background(), crossed), "chat_caller_handle_crossed")
	}
	// The observation spends nothing, before the claim or after it.
	if err := s.check(context.Background(), token); err == nil {
		t.Fatal("check granted an unclaimed dispatch")
	}
	if err := s.claim(context.Background(), token); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.check(context.Background(), token); err != nil {
			t.Fatal(err)
		}
	}
}

func TestChatCallerWireFailedClaimIsNeverRepeatable(t *testing.T) {
	f, _, in, token := chatCallerTicket(t)
	s := f.caller
	ctx := context.Background()
	if err := s.claim(chatCallerCancelled(), token); err == nil {
		t.Fatal("cancelled claim succeeded")
	}
	chatCallerRefused(t, "claim again", s.claim(ctx, token), "chat_caller_dispatch_already_claimed")
	_, err := s.issue(ctx, token)
	chatCallerRefused(t, "issue", err, "chat_caller_issue_unavailable")
	_, err = s.output(ctx, chatCallerAccept(token, in))
	chatCallerRefused(t, "output", err, "chat_caller_output_unavailable")
}

func TestChatCallerWireCardinalityPrecedesEverySpend(t *testing.T) {
	f, _, in, token := chatCallerTicket(t)
	s := f.caller
	ctx := context.Background()
	if err := s.claim(ctx, token); err != nil {
		t.Fatal(err)
	}
	for name, breakIt := range map[string]func(*wire.ChatCallerAccept){
		"no call":     func(a *wire.ChatCallerAccept) { a.Calls = nil },
		"two calls":   func(a *wire.ChatCallerAccept) { a.Calls = append(a.Calls, a.Calls[0]) },
		"no output":   func(a *wire.ChatCallerAccept) { a.Outputs = nil },
		"two outputs": func(a *wire.ChatCallerAccept) { a.Outputs = append(a.Outputs, a.Outputs[0]) },
		"crossed": func(a *wire.ChatCallerAccept) {
			a.Handle.TicketId, a.Calls = "other", nil
		},
	} {
		input := chatCallerAccept(token, in)
		breakIt(&input)
		_, err := s.output(ctx, input)
		chatCallerRefused(t, name, err, "chat_caller_cardinality_invalid")
	}
	if out, err := s.output(ctx, chatCallerAccept(token, in)); err != nil || out == nil {
		t.Fatal("a cardinality refusal spent the output", err)
	}
}

func TestChatCallerWireAttemptsAreIndependent(t *testing.T) {
	ctx := context.Background()
	t.Run("failed output keeps issue", func(t *testing.T) {
		f, _, in, token := chatCallerTicket(t)
		s := f.caller
		if err := s.claim(ctx, token); err != nil {
			t.Fatal(err)
		}
		crossed := chatCallerAccept(token, in)
		crossed.Scope.ThreadId = "other"
		if out, err := s.output(ctx, crossed); out != nil || err == nil {
			t.Fatal("crossed scope accepted")
		}
		_, err := s.output(ctx, chatCallerAccept(token, in))
		chatCallerRefused(t, "second output", err, "chat_caller_output_unavailable")
		if issued, err := s.issue(ctx, token); err != nil || issued == nil {
			t.Fatal("output attempt spent the issue", err)
		}
	})
	t.Run("failed issue keeps output", func(t *testing.T) {
		f, _, in, token := chatCallerTicket(t)
		s := f.caller
		if err := s.claim(ctx, token); err != nil {
			t.Fatal(err)
		}
		if issued, err := s.issue(chatCallerCancelled(), token); issued != nil || err == nil {
			t.Fatal("cancelled issue succeeded")
		}
		_, err := s.issue(ctx, token)
		chatCallerRefused(t, "second issue", err, "chat_caller_issue_unavailable")
		if out, err := s.output(ctx, chatCallerAccept(token, in)); err != nil || out == nil {
			t.Fatal("issue attempt spent the output", err)
		}
	})
	t.Run("accepted output leaves issue to the owner", func(t *testing.T) {
		f, _, in, token := chatCallerTicket(t)
		s := f.caller
		if err := s.claim(ctx, token); err != nil {
			t.Fatal(err)
		}
		if _, err := s.output(ctx, chatCallerAccept(token, in)); err != nil {
			t.Fatal(err)
		}
		if _, err := s.issue(ctx, token); err == nil || err.Error() == "chat_caller_issue_unavailable" {
			t.Fatal("the table refused instead of the owner", err)
		}
		_, err := s.issue(ctx, token)
		chatCallerRefused(t, "second issue", err, "chat_caller_issue_unavailable")
	})
}

func TestChatCallerWireOnlyTheExactReceiptSpendsReturn(t *testing.T) {
	ctx := context.Background()
	accepted := func(t *testing.T) (*callerFixture, wire.ChatCallerReceipt) {
		f, _, in, token := chatCallerTicket(t)
		s := f.caller
		if err := s.claim(ctx, token); err != nil {
			t.Fatal(err)
		}
		chatCallerRefused(t, "before output", s.returned(ctx, wire.ChatCallerReceipt{Handle: token}), "chat_caller_return_unavailable")
		out, err := s.output(ctx, chatCallerAccept(token, in))
		if err != nil {
			t.Fatal(err)
		}
		return f, out.Receipt
	}
	f, receipt := accepted(t)
	s := f.caller
	for name, cross := range map[string]func(*wire.ChatCallerReceipt){
		"receipt": func(r *wire.ChatCallerReceipt) { r.ReceiptId = "other" },
		"hash":    func(r *wire.ChatCallerReceipt) { r.OutputSHA256 = strings.Repeat("d", 64) },
		"bytes":   func(r *wire.ChatCallerReceipt) { r.OutputBytes = "1" },
	} {
		crossed := receipt
		cross(&crossed)
		chatCallerRefused(t, name, s.returned(ctx, crossed), "chat_caller_return_unavailable")
	}
	crossed := receipt
	crossed.Handle.CallId = "other"
	chatCallerRefused(t, "crossed ticket", s.returned(ctx, crossed), "chat_caller_handle_crossed")
	if err := s.returned(ctx, receipt); err != nil || f.count("resolve-computer") != 1 {
		t.Fatal("crossed receipts spent the return", err)
	}
	chatCallerRefused(t, "again", s.returned(ctx, receipt), "chat_caller_return_unavailable")

	f, receipt = accepted(t)
	s = f.caller
	if err := s.returned(chatCallerCancelled(), receipt); err == nil {
		t.Fatal("cancelled return succeeded")
	}
	chatCallerRefused(t, "after a failed return", s.returned(ctx, receipt), "chat_caller_return_unavailable")
}

// Every owner transition takes the Chat gate, so a probe there sees whether the
// table still holds its own lock when it calls out.
type chatCallerGate struct {
	*gate.Mutex
	probe func()
}

func (g *chatCallerGate) Lock() {
	if g.probe != nil {
		g.probe()
	}
	g.Mutex.Lock()
}

func TestChatCallerWireNeverHoldsTheTableAcrossTheOwner(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	owner := &chatCallerGate{Mutex: gate.New()}
	f := withCaller(newChatFixtureGate(t, ctx, owner))
	h := f.start(t, "gated-caller", chatInput(true))
	s := f.caller
	entered := 0
	owner.probe = func() {
		entered++
		if !s.mu.TryLock() {
			t.Fatal("table lock held across the owner")
		}
		s.mu.Unlock()
	}
	step := func(name string, call func() error) {
		before := entered
		if err := call(); err != nil || entered == before {
			t.Fatal(name, err, entered-before)
		}
	}
	in := chatCallerInput(h)
	var token wire.ChatCallerHandle
	var receipt wire.ChatCallerReceipt
	step("begin", func() error {
		v, err := s.begin(ctx, in)
		if v != nil {
			token = *v
		}
		return err
	})
	step("claim", func() error { return s.claim(ctx, token) })
	step("check", func() error { return s.check(ctx, token) })
	step("issue", func() error { _, err := s.issue(ctx, token); return err })
	step("output", func() error {
		v, err := s.output(ctx, chatCallerAccept(token, in))
		if v != nil {
			receipt = v.Receipt
		}
		return err
	})
	step("return", func() error { return s.returned(ctx, receipt) })
}

// The bound is on the whole escaped response, not on the decoded output, and a
// refused publication neither reopens the output nor forgets its receipt.
func TestChatCallerWireOutputFrameBoundIsExact(t *testing.T) {
	ctx := context.Background()
	send := func(t *testing.T, angles, plain int) (*callerFixture, wire.ChatCallerAccept, wire.ChatCallerHandle, *desktop.Outcome, error) {
		f, _, in, token := chatCallerTicket(t)
		if err := f.caller.claim(ctx, token); err != nil {
			t.Fatal(err)
		}
		accept := chatCallerAccept(token, in)
		accept.Outputs[0].Raw = json.RawMessage(`"X"`)
		body := strings.Replace(wireJSON(t, accept), `"raw":"X"`, `"raw":"`+strings.Repeat("<", angles)+strings.Repeat("a", plain)+`"`, 1)
		out, err := f.caller.Methods()["chat.caller.output"].Handle(ctx, desktop.Request{RequestID: "bound", OperationID: "output", Body: []byte(body)})
		return f, accept, token, out, err
	}
	size := func(t *testing.T, f *callerFixture, out *desktop.Outcome) int {
		operation, id := "output", "bound"
		raw, err := json.Marshal(wire.Response{Jsonrpc: "2.0", Id: &id, Result: &wire.Outcome{Status: "ok", RequestId: id, Context: f.ingress.Peer(), OperationId: &operation, Data: out.Data}})
		if err != nil {
			t.Fatal(err)
		}
		return len(raw)
	}
	const angles, probe = 150000, 100000
	f, _, _, out, err := send(t, angles, probe)
	if err != nil {
		t.Fatal(err)
	}
	// Every other byte of the response has a fixed width at six-digit lengths.
	plain := probe + ipc.MaxFrameBytes - size(t, f, out)
	f, _, _, out, err = send(t, angles, plain)
	if err != nil || size(t, f, out) != ipc.MaxFrameBytes {
		t.Fatal("a response of exactly one frame", err)
	}
	f, accept, token, out, err := send(t, angles, plain+1)
	if out != nil {
		t.Fatal("over-bound response published")
	}
	chatCallerRefused(t, "over bound", err, "chat_caller_frame_bound")
	_, err = f.caller.output(ctx, accept)
	chatCallerRefused(t, "reopen", err, "chat_caller_output_unavailable")
	if f.caller.records[token.TicketId].receipt == nil {
		t.Fatal("receipt forgotten")
	}
}
