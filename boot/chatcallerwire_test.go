package boot

// Real framed transport, Chat lifecycle and Browser adapter. Persistence and
// physical browser are controlled; no native child, socket or provider starts.
import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	wire "github.com/legrch/farol/gen/desktop/v1"
	turndesktop "github.com/legrch/farol/modules/chat/desktop/turn"
	"github.com/legrch/farol/modules/chat/infra/gate"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/desktop"
	"strings"
	"testing"
)

func chatCallerInput(h turndesktop.Handle) wire.ChatCallerBegin {
	identity := `{"rootTurnId":"root","sessionId":"session","threadId":"thread","turnId":"turn"}`
	hash := sha256.Sum256([]byte(identity))
	tag := hex.EncodeToString(hash[:])[:16]
	return wire.ChatCallerBegin{HandleId: h.ID, ProducerOperationId: "producer-operation", RelayBinding: strings.Repeat("a", 64), RequestSHA256: strings.Repeat("b", 64), Scope: wire.ChatCallerScope{SessionId: "session", ThreadId: "thread", TurnId: "turn", RootTurnId: "root", Model: "chatgpt"}, Call: wire.ChatCallerFunction{ItemId: "fc_original", CallId: "farol_call_" + tag + strings.Repeat("c", 16), Name: "read_file", Arguments: `{"path":"note.md"}`}}
}
func chatCallerAccept(token wire.ChatCallerHandle, in wire.ChatCallerBegin) wire.ChatCallerAccept {
	return wire.ChatCallerAccept{Handle: token, Scope: in.Scope, Calls: []wire.ChatCallerFunction{in.Call}, Outputs: []wire.ChatCallerFunctionOutput{{CallId: in.Call.CallId, Raw: json.RawMessage(`[{"type":"input_text","text":"external 🍐 output"}]`)}}}
}
func TestChatCallerWireRoundOutputReceiptAndSameConversation(t *testing.T) {
	f := newChatComputerFixture(t)
	h := f.start(t, "external-chat", chatComputerInput(true))
	computer, store, native, _ := f.computer(t)
	p := chatComputerWireConnect(t, f, computer)
	in := chatCallerInput(h)
	token := taskWireTestData[wire.ChatCallerHandle](t, p.call("chat.caller.begin", "begin", chatComputerWireJSON(t, in)), "ChatCallerHandle")
	if token.TicketId == "" || token.HandleId != h.ID || token.CallId != in.Call.CallId || token.ProducerOperationId != in.ProducerOperationId {
		t.Fatal(token)
	}
	frames := taskWireTestData[wire.ChatFrames](t, p.call("chat.conversation.events", "", chatComputerWireJSON(t, wire.ChatEventsRequest{HandleId: h.ID, AfterSequence: "0"})), "ChatFrames")
	complete, calls := 0, 0
	firstResponse := ""
	for _, frame := range frames.Frames {
		var v map[string]any
		json.Unmarshal(frame.Data, &v)
		if frame.Kind == "response.completed" {
			complete++
			firstResponse = v["response"].(map[string]any)["id"].(string)
		}
		if frame.Kind == "response.function_call_arguments.done" {
			calls++
		}
	}
	if complete != 1 || calls != 1 || f.count("resolve-computer") != 0 {
		t.Fatal("wrong first HTTP round")
	}
	r, err := h.Conversation.Result(context.Background())
	if r != nil || err == nil || err.Error() != "CHAT_LIFECYCLE_UNSETTLED" {
		t.Fatal("HTTP completion exposed a final Chat result", r, err)
	}
	taskWireTestData[wire.Empty](t, p.call("chat.caller.claim", "claim", chatComputerWireJSON(t, token)), "Empty")
	chatComputerWireNotOK(t, p.call("chat.caller.claim", "claim-again", chatComputerWireJSON(t, token)))
	out := taskWireTestData[wire.ChatCallerOutput](t, p.call("chat.caller.output", "output", chatComputerWireJSON(t, chatCallerAccept(token, in))), "ChatCallerOutput")
	if out.Output != "external 🍐 output" || out.Receipt.Handle != token || out.Receipt.ReceiptId == "" || out.Receipt.OutputBytes != fmt.Sprint(len(out.Output)) || f.count("resolve-computer") != 0 {
		t.Fatal("output acceptance became receipt", out)
	}
	// Read and frame ACK are transport observations only, even after output arrived.
	after := frames.Frames[len(frames.Frames)-1].Sequence
	next := taskWireTestData[wire.ChatFrames](t, p.call("chat.conversation.events", "", chatComputerWireJSON(t, wire.ChatEventsRequest{HandleId: h.ID, AfterSequence: after})), "ChatFrames")
	if len(next.Frames) != 1 || next.Frames[0].Kind != "response.created" {
		t.Fatal("missing next HTTP round")
	}
	taskWireTestData[wire.ChatFrameAckResult](t, p.call("chat.conversation.frame.ack", "frame-ack", chatComputerWireJSON(t, wire.ChatFrameAck{HandleId: h.ID, Sequence: after})), "ChatFrameAckResult")
	if f.count("resolve-computer") != 0 {
		t.Fatal("frame ACK resolved tool")
	}
	taskWireTestData[wire.Empty](t, p.call("chat.caller.return", "return", chatComputerWireJSON(t, out.Receipt)), "Empty")
	chatComputerWireNotOK(t, p.call("chat.caller.return", "return-again", chatComputerWireJSON(t, out.Receipt)))
	result := f.finish(t, h)
	if result.Text != "Useful before tool. Continued after read." || f.physical.sends != 1 || f.count("request-computer") != 1 || f.count("resolve-computer") != 1 || native.calls != 0 || store.admits != 0 {
		t.Fatal("external call executed internally or replaced conversation", result)
	}
	final := taskWireTestData[wire.ChatFrames](t, p.call("chat.conversation.events", "", chatComputerWireJSON(t, wire.ChatEventsRequest{HandleId: h.ID, AfterSequence: after})), "ChatFrames")
	found := false
	for _, frame := range final.Frames {
		if frame.Kind == "response.completed" {
			var v map[string]any
			json.Unmarshal(frame.Data, &v)
			r := v["response"].(map[string]any)
			if r["id"] == firstResponse || !strings.Contains(string(frame.Data), "Continued after read.") || strings.Contains(string(frame.Data), "Useful before tool.") {
				t.Fatal("replayed first round into final", string(frame.Data))
			}
			found = true
		}
	}
	if !found {
		t.Fatal("missing true final")
	}
	raw, err := json.Marshal(p.frames)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("CHAT_CALLER_CONTROLLED_FRAMES %s", raw)
}
func TestChatCallerWireUnknownIntentAndReturnNeverReplay(t *testing.T) {
	for _, fault := range []string{"request-computer", "resolve-computer"} {
		t.Run(fault, func(t *testing.T) {
			f := newChatComputerFixture(t)
			h := f.start(t, "unknown-caller", chatComputerInput(true))
			computer, store, native, _ := f.computer(t)
			p := chatComputerWireConnect(t, f, computer)
			in := chatCallerInput(h)
			if fault == "request-computer" {
				f.journal.fail = fault
				chatComputerWireNotOK(t, p.call("chat.caller.begin", "begin", chatComputerWireJSON(t, in)))
			} else {
				token := taskWireTestData[wire.ChatCallerHandle](t, p.call("chat.caller.begin", "begin", chatComputerWireJSON(t, in)), "ChatCallerHandle")
				taskWireTestData[wire.Empty](t, p.call("chat.caller.claim", "claim", chatComputerWireJSON(t, token)), "Empty")
				out := taskWireTestData[wire.ChatCallerOutput](t, p.call("chat.caller.output", "output", chatComputerWireJSON(t, chatCallerAccept(token, in))), "ChatCallerOutput")
				f.journal.fail = fault
				for _, operation := range []string{"return", "retry"} {
					chatComputerWireNotOK(t, p.call("chat.caller.return", operation, chatComputerWireJSON(t, out.Receipt)))
				}
				chatComputerWireNotOK(t, p.call("chat.caller.claim", "claim-again", chatComputerWireJSON(t, token)))
			}
			in.ProducerOperationId = "replacement"
			chatComputerWireNotOK(t, p.call("chat.caller.begin", "replacement", chatComputerWireJSON(t, in)))
			if f.count(fault) != 1 || f.count("request-computer") != 1 || f.physical.sends != 1 || native.calls != 0 || store.admits != 0 {
				t.Fatal("unknown replayed effect")
			}
		})
	}
}
func TestChatCallerWireCrossedContinuationAndReceiptRefused(t *testing.T) {
	for _, fault := range []string{"scope", "arguments", "call-id", "ticket", "receipt-id", "output-hash", "output-bytes", "cancel"} {
		t.Run(fault, func(t *testing.T) {
			f := newChatComputerFixture(t)
			h := f.start(t, "crossed-caller", chatComputerInput(true))
			computer, _, native, _ := f.computer(t)
			p := chatComputerWireConnect(t, f, computer)
			in := chatCallerInput(h)
			token := taskWireTestData[wire.ChatCallerHandle](t, p.call("chat.caller.begin", "begin", chatComputerWireJSON(t, in)), "ChatCallerHandle")
			taskWireTestData[wire.Empty](t, p.call("chat.caller.claim", "claim", chatComputerWireJSON(t, token)), "Empty")
			input := chatCallerAccept(token, in)
			switch fault {
			case "scope":
				input.Scope.ThreadId = "other"
			case "arguments":
				input.Calls[0].Arguments = `{"path":"other"}`
			case "call-id":
				input.Outputs[0].CallId = "other"
			case "ticket":
				input.Handle.TicketId = "other"
			}
			if fault == "scope" || fault == "arguments" || fault == "call-id" || fault == "ticket" {
				chatComputerWireNotOK(t, p.call("chat.caller.output", "output", chatComputerWireJSON(t, input)))
			} else {
				out := taskWireTestData[wire.ChatCallerOutput](t, p.call("chat.caller.output", "output", chatComputerWireJSON(t, input)), "ChatCallerOutput")
				switch fault {
				case "receipt-id":
					out.Receipt.ReceiptId = "other"
				case "output-hash":
					out.Receipt.OutputSHA256 = strings.Repeat("d", 64)
				case "output-bytes":
					out.Receipt.OutputBytes = "1"
				case "cancel":
					_ = h.Conversation.Cancel(context.Background())
				}
				chatComputerWireNotOK(t, p.call("chat.caller.return", "return", chatComputerWireJSON(t, out.Receipt)))
			}
			if f.count("resolve-computer") != 0 || f.physical.sends != 1 || native.calls != 0 {
				t.Fatal("crossed input settled or executed")
			}
		})
	}
}
func TestChatCallerWireInternalReadNeverEmitsExternalCall(t *testing.T) {
	f := newChatComputerFixture(t)
	h := f.start(t, "internal-only", chatComputerInput(true))
	computer, store, native, _ := f.computer(t)
	p := chatComputerWireConnect(t, f, computer)
	read := taskWireTestData[wire.ChatComputerOutput](t, p.call("chat.computer.read", "internal-read", chatComputerWireJSON(t, chatComputerWireInput(h))), "ChatComputerOutput")
	chatComputerWireNotOK(t, p.call("chat.caller.begin", "external", chatComputerWireJSON(t, chatCallerInput(h))))
	frames, err := h.Conversation.Events(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range frames {
		if strings.Contains(string(f.JSON), "function_call") {
			t.Fatal("already executed read became external call")
		}
	}
	taskWireTestData[wire.Empty](t, p.call("chat.computer.return", "read-return", chatComputerWireJSON(t, read.Receipt)), "Empty")
	f.finish(t, h)
	if native.calls != 1 || store.admits != 1 || f.count("request-computer") != 1 || f.count("resolve-computer") != 1 {
		t.Fatal("mixed executor")
	}
}
func TestChatCallerWireClosedBoundaryAndUnclaimedOutput(t *testing.T) {
	f := newChatComputerFixture(t)
	h := f.start(t, "closed-caller", chatComputerInput(true))
	computer, _, native, _ := f.computer(t)
	p := chatComputerWireConnect(t, f, computer)
	in := chatCallerInput(h)
	raw := chatComputerWireJSON(t, in)
	for _, extra := range []string{`"ownerId":"other"`, `"returned":true`, `"grant":{}`, `"handleId":"duplicate"`} {
		chatComputerWireNotOK(t, p.call("chat.caller.begin", "invalid", strings.TrimSuffix(raw, "}")+","+extra+"}"))
	}
	token := taskWireTestData[wire.ChatCallerHandle](t, p.call("chat.caller.begin", "begin", raw), "ChatCallerHandle")
	chatComputerWireNotOK(t, p.call("chat.caller.output", "unclaimed", chatComputerWireJSON(t, chatCallerAccept(token, in))))
	_ = h.Conversation.Cancel(context.Background())
	chatComputerWireNotOK(t, p.call("chat.caller.claim", "closed", chatComputerWireJSON(t, token)))
	if f.count("resolve-computer") != 0 || f.count("request-computer") != 1 || f.physical.sends != 1 || native.calls != 0 {
		t.Fatal("closed boundary executed")
	}
}

func TestChatCallerWireFreezeBlocksDispatchButAllowsOriginalReturn(t *testing.T) {
	for _, claimed := range []bool{false, true} {
		t.Run(fmt.Sprint(claimed), func(t *testing.T) {
			f := newChatComputerFixture(t)
			h := f.start(t, "freeze-caller", chatComputerInput(true))
			computer, _, native, _ := f.computer(t)
			p := chatComputerWireConnect(t, f, computer)
			in := chatCallerInput(h)
			token := taskWireTestData[wire.ChatCallerHandle](t, p.call("chat.caller.begin", "begin", chatComputerWireJSON(t, in)), "ChatCallerHandle")
			if claimed {
				taskWireTestData[wire.Empty](t, p.call("chat.caller.claim", "claim", chatComputerWireJSON(t, token)), "Empty")
			}
			if err := f.service.FreezeAdmissions(context.Background()); err != nil {
				t.Fatal(err)
			}
			if !claimed {
				chatComputerWireNotOK(t, p.call("chat.caller.claim", "frozen-claim", chatComputerWireJSON(t, token)))
				chatComputerWireNotOK(t, p.call("chat.caller.output", "output", chatComputerWireJSON(t, chatCallerAccept(token, in))))
				if f.count("resolve-computer") != 0 {
					t.Fatal("unclaimed frozen output settled")
				}
			} else {
				out := taskWireTestData[wire.ChatCallerOutput](t, p.call("chat.caller.output", "output", chatComputerWireJSON(t, chatCallerAccept(token, in))), "ChatCallerOutput")
				taskWireTestData[wire.Empty](t, p.call("chat.caller.return", "return", chatComputerWireJSON(t, out.Receipt)), "Empty")
				if f.count("resolve-computer") != 1 {
					t.Fatal("known original receipt lost under freeze")
				}
			}
			if f.count("request-computer") != 1 || f.physical.sends != 1 || native.calls != 0 {
				t.Fatal("freeze created new effect")
			}
		})
	}
}

// The former 1,024-record ceiling refused every later caller round of a
// backend lifetime. Records are retained, never counted against a bound.
func TestChatCallerWireOutlivesFormerLifetimeRecordBudget(t *testing.T) {
	f := newChatComputerFixture(t)
	h := f.start(t, "budget-caller", chatComputerInput(true))
	computer, _, _, _ := f.computer(t)
	p := chatComputerWireConnect(t, f, computer)
	for n := range 1500 {
		f.ingress.caller.records[fmt.Sprintf("settled-%d", n)] = &chatCallerRecord{}
		f.ingress.caller.handles[fmt.Sprintf("settled-handle-%d", n)] = true
	}
	in := chatCallerInput(h)
	token := taskWireTestData[wire.ChatCallerHandle](t, p.call("chat.caller.begin", "begin", chatComputerWireJSON(t, in)), "ChatCallerHandle")
	if token.TicketId == "" || token.HandleId != h.ID {
		t.Fatal("round past the former budget was refused", token)
	}
	// Settle a real record past the former budget. The record keeps its key and
	// every later step on the ticket behaves as it always did.
	taskWireTestData[wire.Empty](t, p.call("chat.caller.claim", "claim", chatComputerWireJSON(t, token)), "Empty")
	out := taskWireTestData[wire.ChatCallerOutput](t, p.call("chat.caller.output", "output", chatComputerWireJSON(t, chatCallerAccept(token, in))), "ChatCallerOutput")
	taskWireTestData[wire.Empty](t, p.call("chat.caller.return", "return", chatComputerWireJSON(t, out.Receipt)), "Empty")
	if f.ingress.caller.records[token.TicketId] == nil || len(f.ingress.caller.records) != 1501 {
		t.Fatal("returned record left the table", len(f.ingress.caller.records))
	}
	chatComputerWireNotOK(t, p.call("chat.caller.return", "return-again", chatComputerWireJSON(t, out.Receipt)))
	chatComputerWireNotOK(t, p.call("chat.caller.check", "", chatComputerWireJSON(t, token)))
	// The one-call-per-handle tombstone is unchanged.
	in.ProducerOperationId = "replacement"
	chatComputerWireNotOK(t, p.call("chat.caller.begin", "replacement", chatComputerWireJSON(t, in)))
}

// One begun ticket over a live tool round, driven without the transport so the
// table's own refusals are observable.
func chatCallerTicket(t *testing.T) (*chatComputerFixture, turndesktop.Handle, wire.ChatCallerBegin, wire.ChatCallerHandle) {
	t.Helper()
	f := newChatComputerFixture(t)
	h := f.start(t, "table-caller", chatComputerInput(true))
	in := chatCallerInput(h)
	token, err := f.ingress.caller.begin(context.Background(), in)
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
	f := newChatComputerFixture(t)
	h := f.start(t, "install-caller", chatComputerInput(true))
	s := f.ingress.caller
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
			f := newChatComputerFixture(t)
			h := f.start(t, "failed-begin", chatComputerInput(true))
			s := f.ingress.caller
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
	f := newChatComputerFixture(t)
	s := f.ingress.caller
	created, err := turndesktop.FixtureOf(f.ingress.Ingress).Create(context.Background(), "unsent", chatComputerInput(true))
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
	s := f.ingress.caller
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
	s := f.ingress.caller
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
	s := f.ingress.caller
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
		s := f.ingress.caller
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
		s := f.ingress.caller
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
		s := f.ingress.caller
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
	accepted := func(t *testing.T) (*chatComputerFixture, wire.ChatCallerReceipt) {
		f, _, in, token := chatCallerTicket(t)
		s := f.ingress.caller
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
	s := f.ingress.caller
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
	s = f.ingress.caller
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
	f := newChatComputerFixtureGate(t, ctx, owner)
	h := f.start(t, "gated-caller", chatComputerInput(true))
	s := f.ingress.caller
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
	send := func(t *testing.T, angles, plain int) (*chatComputerFixture, wire.ChatCallerAccept, wire.ChatCallerHandle, *desktop.Outcome, error) {
		f, _, in, token := chatCallerTicket(t)
		if err := f.ingress.caller.claim(ctx, token); err != nil {
			t.Fatal(err)
		}
		accept := chatCallerAccept(token, in)
		accept.Outputs[0].Raw = json.RawMessage(`"X"`)
		body := strings.Replace(chatComputerWireJSON(t, accept), `"raw":"X"`, `"raw":"`+strings.Repeat("<", angles)+strings.Repeat("a", plain)+`"`, 1)
		out, err := f.ingress.caller.Methods()["chat.caller.output"].Handle(ctx, desktop.Request{RequestID: "bound", OperationID: "output", Body: []byte(body)})
		return f, accept, token, out, err
	}
	size := func(t *testing.T, f *chatComputerFixture, out *desktop.Outcome) int {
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
	_, err = f.ingress.caller.output(ctx, accept)
	chatCallerRefused(t, "reopen", err, "chat_caller_output_unavailable")
	if f.ingress.caller.records[token.TicketId].receipt == nil {
		t.Fatal("receipt forgotten")
	}
}
